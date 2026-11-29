// Package tgid defines core Telegram domain scalar types (account IDs,
// 32-bit MTProto message/folder IDs, and 32-bit Unix timestamps). It is a
// leaf package so every layer (session storage, auth server, user pool,
// Telegram client plumbing, messages, presentation, tools) can share one set
// of validated types without import cycles.
package tgid

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

// UserID is a numeric Telegram user (account) identifier, as returned in
// tg.User.ID. It is a distinct type so that user ids cannot be silently mixed
// with chat ids, message ids, or other int64-shaped values.
type UserID int64

// Int64 returns the raw numeric value for APIs that require int64.
func (id UserID) Int64() int64 { return int64(id) }

// String renders the id in decimal (implements fmt.Stringer).
func (id UserID) String() string { return strconv.FormatInt(int64(id), 10) }

// Parse converts a decimal string into a UserID. Telegram user ids are
// positive; zero or negative values are rejected.
func Parse(s string) (UserID, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("tgid: parsing %q: %w", s, err)
	}
	if n <= 0 {
		return 0, fmt.Errorf("tgid: user id must be positive, got %d", n)
	}
	return UserID(n), nil
}

// MessageID is a positive 32-bit MTProto message or forum topic ID
// (1 .. math.MaxInt32). The zero value means absent/unset.
type MessageID int32

// NewMessageID validates that id fits in a positive 32-bit MTProto message ID.
func NewMessageID(id int) (MessageID, error) {
	if id <= 0 || id > math.MaxInt32 {
		return 0, fmt.Errorf("tgid: message id must be between 1 and %d, got %d", math.MaxInt32, id)
	}
	return MessageID(id), nil
}

// ParseMessageID parses a decimal string into a positive 32-bit MessageID.
func ParseMessageID(s string) (MessageID, error) {
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("tgid: parsing message id %q: %w", s, err)
	}
	if n <= 0 {
		return 0, fmt.Errorf("tgid: message id must be positive, got %d", n)
	}
	return MessageID(n), nil
}

func (id MessageID) Int() int       { return int(id) }
func (id MessageID) Int32() int32   { return int32(id) }
func (id MessageID) IsZero() bool   { return id == 0 }
func (id MessageID) Valid() bool    { return id > 0 }
func (id MessageID) String() string { return strconv.FormatInt(int64(id), 10) }

// FolderID is a 32-bit Telegram dialog filter (folder) identifier.
// 0 is "All chats", 1 is "Archive", and custom user folders start at 2.
type FolderID int32

const (
	FolderAllChats    FolderID = 0
	FolderArchive     FolderID = 1
	MinCustomFolderID FolderID = 2
)

// NewCustomFolderID validates that id is a valid custom folder ID (2 .. MaxInt32).
func NewCustomFolderID(id int) (FolderID, error) {
	if id < int(MinCustomFolderID) || id > math.MaxInt32 {
		return 0, fmt.Errorf("tgid: custom folder id must be between %d and %d, got %d", MinCustomFolderID, math.MaxInt32, id)
	}
	return FolderID(id), nil
}

func (id FolderID) Int() int { return int(id) }

// UnixTime is a 32-bit signed MTProto Unix timestamp (seconds since epoch,
// capped at math.MaxInt32 = 2038-01-19T03:14:07Z). Zero means unset/unmuted.
type UnixTime int32

// MaxUnixTime is the largest representable 32-bit MTProto Unix timestamp
// (also Telegram's "muted forever" sentinel).
const MaxUnixTime UnixTime = math.MaxInt32

// UnixTimeFrom converts t to a strict 32-bit positive UnixTime, rejecting
// timestamps outside [1, math.MaxInt32] so callers never silently truncate on
// the wire (e.g. schedule_date past 2038).
func UnixTimeFrom(t time.Time) (UnixTime, error) {
	sec := t.Unix()
	if sec <= 0 || sec > math.MaxInt32 {
		return 0, fmt.Errorf("timestamp %s is outside Telegram's 32-bit range (up to %s)", t.UTC().Format(time.RFC3339), time.Unix(math.MaxInt32, 0).UTC().Format(time.RFC3339))
	}
	return UnixTime(sec), nil
}

// ClampUnixTime clamps a 64-bit Unix second count into [1, math.MaxInt32] for
// MTProto date filter bounds (offset_date, min_date, max_date) so wide windows
// such as "2099-01-01" saturate instead of wrapping to negative int32 values.
func ClampUnixTime(sec int64) UnixTime {
	if sec < 1 {
		return 1
	}
	if sec > math.MaxInt32 {
		return MaxUnixTime
	}
	return UnixTime(sec)
}

// MuteUntil computes the 32-bit mute_until timestamp for a positive duration
// from now, saturating at MaxUnixTime (muted forever) instead of overflowing
// int32 into the past.
func MuteUntil(now time.Time, durationSeconds int) UnixTime {
	base := now.Unix()
	target := base + int64(durationSeconds)
	if target < base || target >= math.MaxInt32 {
		return MaxUnixTime
	}
	if target < 1 {
		return 1
	}
	return UnixTime(target)
}

func (u UnixTime) Int() int { return int(u) }
func (u UnixTime) Time() time.Time {
	return time.Unix(int64(u), 0).UTC()
}
