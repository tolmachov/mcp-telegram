package internal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/tolmachov/mcp-telegram/internal/authsrv"
	"github.com/tolmachov/mcp-telegram/internal/config"
	"github.com/tolmachov/mcp-telegram/internal/flags"
	"github.com/tolmachov/mcp-telegram/internal/keyring"
	"github.com/tolmachov/mcp-telegram/internal/server"
	"github.com/tolmachov/mcp-telegram/internal/sessionstore"
	"github.com/tolmachov/mcp-telegram/internal/summarize"
	"github.com/tolmachov/mcp-telegram/internal/tgclient"
)

// Version contains semantic version number of application.
var Version = "dev"

const serviceName = "mcp-telegram"

// errMissingCredentials is what login and logout report when the API
// credentials are unset. Unlike `run`, they are interactive and must report it
// directly instead of deferring to the MCP peer (see Server.Run).
var errMissingCredentials = fmt.Errorf("%s and %s are required (set via env, flags, or 'config set')", flags.EnvTelegramAPIID, flags.EnvTelegramAPIHash)

// resolveCredentials builds the Telegram client Config for cmd: the API ID and
// hash from their flags or the secure config store, and the flood-wait ceiling
// from its flag. Unset credentials are left zero for the caller to judge.
func resolveCredentials(cmd *cli.Command) (*tgclient.Config, error) {
	resolver, err := config.NewResolver(cmd)
	if err != nil {
		return nil, err
	}
	return resolveCredentialsWith(cmd, resolver)
}

func resolveCredentialsWith(cmd *cli.Command, resolver *config.Resolver) (*tgclient.Config, error) {
	apiID, err := resolver.Int(flags.APIID, flags.EnvTelegramAPIID)
	if err != nil {
		return nil, err
	}
	apiHash, err := resolver.String(flags.APIHash, flags.EnvTelegramAPIHash)
	if err != nil {
		return nil, err
	}
	return &tgclient.Config{
		APIID:            apiID,
		APIHash:          apiHash,
		FloodWaitMaxWait: time.Duration(cmd.Int(flags.FloodWaitMaxSecs)) * time.Second,
	}, nil
}

// buildAuthOptions assembles HTTP auth and returns its optional storage cleanup.
func buildAuthOptions(ctx context.Context, cmd *cli.Command) (*authsrv.Config, sessionstore.Store, func() error, error) {
	allow, err := authsrv.ParseAllowlist(cmd.StringSlice(flags.AuthAllowedUsers))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("--%s: %w", flags.AuthAllowedUsers, err)
	}

	keys, err := keyring.Parse(cmd.StringSlice(flags.AuthTokenKey))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("--%s: %w", flags.AuthTokenKey, err)
	}

	// authsrv.New validates the rest of the configuration when the HTTP
	// server starts.
	cfg := &authsrv.Config{
		IssuerURL:        cmd.String(flags.AuthIssuerURL),
		Allow:            allow,
		Keys:             keys,
		ExtraRedirects:   cmd.StringSlice(flags.AuthAllowedRedirects),
		TrustedProxyHops: cmd.Int(flags.AuthTrustedProxyHops),
	}

	project := cmd.String(flags.AuthFirestoreProject)
	database := cmd.String(flags.AuthFirestoreDatabase)
	dir := cmd.String(flags.AuthSessionDir)
	cipher := sessionstore.NewCipher(keys, cfg.IssuerURL)
	switch {
	case (project != "" || database != "") && dir != "":
		return nil, nil, nil, fmt.Errorf("cloud storage and --%s are mutually exclusive", flags.AuthSessionDir)
	case project != "" || database != "":
		fs, err := sessionstore.NewFirestore(ctx, project, database)
		if err != nil {
			return nil, nil, nil, err
		}
		return cfg, sessionstore.Encrypted(fs, cipher), fs.Close, nil
	case dir != "":
		fs, err := sessionstore.NewFS(dir)
		if err != nil {
			return nil, nil, nil, err
		}
		return cfg, sessionstore.Encrypted(fs, cipher), nil, nil
	default:
		return nil, nil, nil, fmt.Errorf("HTTP requires --%s and --%s, or --%s", flags.AuthFirestoreProject, flags.AuthFirestoreDatabase, flags.AuthSessionDir)
	}
}

// New creates a new instance of application.
func New(in io.Reader, out, errOut io.Writer) *cli.Command {
	return &cli.Command{
		Name:      serviceName,
		Version:   Version,
		Usage:     "MCP server for Telegram integration",
		Reader:    in,
		Writer:    out,
		ErrWriter: errOut,
		Commands: []*cli.Command{
			{
				Name:  "run",
				Usage: "Run the MCP server",
				Flags: []cli.Flag{
					flags.APIIDFlag(),
					flags.APIHashFlag(),
					flags.AllowedPathsFlag(),
					flags.SummarizeProviderFlag(),
					flags.SummarizeModelFlag(),
					flags.OllamaURLFlag(),
					flags.GeminiAPIKeyFlag(),
					flags.AnthropicAPIKeyFlag(),
					flags.SummarizeBatchTokensFlag(),
					flags.MediaMaxBytesFlag(),
					flags.TGRateLimitRPSFlag(),
					flags.PinnedRefreshSecsFlag(),
					flags.FloodWaitMaxSecsFlag(),
					flags.VariantFlag(),
					flags.TransportFlag(),
					flags.HTTPAddrFlag(),
					flags.LogFormatFlag(),
					flags.LogLevelFlag(),
					flags.AuthIssuerURLFlag(),
					flags.AuthAllowedUsersFlag(),
					flags.AuthTokenKeyFlag(),
					flags.AuthAllowedRedirectsFlag(),
					flags.AuthFirestoreProjectFlag(),
					flags.AuthFirestoreDatabaseFlag(),
					flags.AuthSessionDirFlag(),
					flags.AuthTrustedProxyHopsFlag(),
				},
				Action: func(ctx context.Context, cmd *cli.Command) (retErr error) {
					// Credential validation is intentionally NOT performed here.
					// Server.Run handles missing/invalid credentials itself: over
					// stdio it serves login-required mode, which names the problem
					// in the server's own instructions and tool list. Exiting the
					// process here would just look like "Server disconnected".
					// login/logout still pre-flight-validate because they are
					// interactive commands without an MCP peer to report to.
					resolver, err := config.NewResolver(cmd)
					if err != nil {
						return err
					}
					cfg, err := resolveCredentialsWith(cmd, resolver)
					if err != nil {
						return err
					}
					transport := cmd.String(flags.Transport)
					var authCfg *authsrv.Config
					var store sessionstore.Store
					var cleanup func() error
					if transport == server.TransportHTTP {
						authCfg, store, cleanup, err = buildAuthOptions(ctx, cmd)
						if err != nil {
							return err
						}
						if cleanup != nil {
							// Run drains HTTP and closes auth/pool consumers before storage cleanup.
							defer func() { retErr = errors.Join(retErr, cleanup()) }()
						}
					}
					httpAddr, err := config.ResolveHTTPAddr(cmd.String(flags.HTTPAddr), cmd.IsSet(flags.HTTPAddr), os.LookupEnv)
					if err != nil {
						return err
					}
					serverOpts := server.Options{
						Config:       cfg,
						Version:      Version,
						Auth:         authCfg,
						SessionStore: store,
						AllowedPaths: cmd.StringSlice(flags.AllowedPaths),
						Summarize: summarize.Config{
							Provider:  summarize.ProviderName(cmd.String(flags.SummarizeProvider)),
							Model:     cmd.String(flags.SummarizeModel),
							OllamaURL: cmd.String(flags.OllamaURL),
							GeminiAPIKey: func() (string, error) {
								return resolver.String(flags.GeminiAPIKey, flags.EnvGeminiAPIKey)
							},
							AnthropicAPIKey: func() (string, error) {
								return resolver.String(flags.AnthropicAPIKey, flags.EnvAnthropicAPIKey)
							},
							BatchTokens: cmd.Int(flags.SummarizeBatchTokens),
						},
						MediaMaxBytes:  cmd.Int(flags.MediaMaxBytes),
						TGRateLimitRPS: cmd.Int(flags.TGRateLimitRPS),
						PinnedRefresh:  time.Duration(cmd.Int(flags.PinnedRefreshSecs)) * time.Second,
						Variant:        cmd.String(flags.Variant),
						Transport:      transport,
						HTTPAddr:       httpAddr,
						LogFormat:      cmd.String(flags.LogFormat),
						LogLevel:       cmd.String(flags.LogLevel),
						Stdin:          cmd.Root().Reader,
						Stdout:         cmd.Root().Writer,
						ErrOut:         cmd.Root().ErrWriter,
					}
					srv, err := server.New(serverOpts)
					if err != nil {
						return err
					}
					return srv.Run(ctx)
				},
			},
			{
				Name:  "login",
				Usage: "Login to Telegram",
				Flags: []cli.Flag{
					flags.APIIDFlag(),
					flags.APIHashFlag(),
					flags.PhoneFlag(),
					flags.QRFlag(),
					flags.FloodWaitMaxSecsFlag(),
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					useQR, phone := cmd.Bool(flags.QR), cmd.String(flags.Phone)
					if useQR && phone != "" {
						return errors.New("--qr and --phone are mutually exclusive")
					}
					if !useQR && phone == "" {
						return errors.New("--phone is required unless --qr is set")
					}
					cfg, err := resolveCredentials(cmd)
					if err != nil {
						return err
					}
					if cfg.APIID == 0 || cfg.APIHash == "" {
						return errMissingCredentials
					}
					if useQR {
						return tgclient.LoginQR(ctx, cfg, cmd.Root().Reader, cmd.Root().Writer)
					}
					return tgclient.Login(ctx, cfg, phone, cmd.Root().Reader, cmd.Root().Writer)
				},
			},
			{
				Name:  "logout",
				Usage: "Logout from Telegram",
				Flags: []cli.Flag{
					flags.APIIDFlag(),
					flags.APIHashFlag(),
					flags.FloodWaitMaxSecsFlag(),
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					cfg, err := resolveCredentials(cmd)
					if err != nil {
						return err
					}
					if cfg.APIID == 0 || cfg.APIHash == "" {
						return errMissingCredentials
					}
					return tgclient.Logout(ctx, cfg, cmd.Root().Writer)
				},
			},
			{
				Name:  "config",
				Usage: "Manage secure configuration values",
				Commands: []*cli.Command{
					{
						Name:      "set",
						Usage:     "Store a config value securely (keys: api-id, api-hash, anthropic, gemini)",
						ArgsUsage: "<key> <value>",
						Action:    configSetAction,
					},
					{
						Name:   "list",
						Usage:  "List stored config keys",
						Action: configListAction,
					},
					{
						Name:      "delete",
						Usage:     "Remove a stored config value",
						ArgsUsage: "<key>",
						Action:    configDeleteAction,
					},
				},
			},
		},
	}
}
