package tgid

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserIDRoundTripAndValidation(t *testing.T) {
	id, err := Parse("123456")
	require.NoError(t, err)
	assert.Equal(t, int64(123456), id.Int64())
	assert.Equal(t, "123456", id.String())
	for _, input := range []string{"", "not-a-number", "0", "-1"} {
		_, err := Parse(input)
		assert.Error(t, err, input)
	}
}

func TestMessageIDValidation(t *testing.T) {
	id, err := ParseMessageID("42")
	require.NoError(t, err)
	assert.Equal(t, 42, id.Int())
	assert.Equal(t, int32(42), id.Int32())
	assert.True(t, id.Valid())
	assert.False(t, id.IsZero())
	assert.Equal(t, "42", id.String())

	for _, bad := range []string{"", "0", "-1", "3000000000", "abc"} {
		_, err := ParseMessageID(bad)
		assert.Error(t, err, bad)
	}

	_, err = NewMessageID(0)
	assert.Error(t, err)
	_, err = NewMessageID(math.MaxInt32 + 1)
	assert.Error(t, err)
}

func TestUnixTimeBoundsAndMuteUntil(t *testing.T) {
	_, err := UnixTimeFrom(time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC))
	assert.Error(t, err)

	u, err := UnixTimeFrom(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), u.Time())

	assert.Equal(t, MaxUnixTime, ClampUnixTime(4070908800))
	assert.Equal(t, UnixTime(1), ClampUnixTime(-50))

	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, MaxUnixTime, MuteUntil(now, 500_000_000))
	assert.Equal(t, MaxUnixTime, MuteUntil(now, math.MaxInt))
	assert.Equal(t, ClampUnixTime(now.Unix()+3600), MuteUntil(now, 3600))
}

func TestCustomFolderID(t *testing.T) {
	id, err := NewCustomFolderID(2)
	require.NoError(t, err)
	assert.Equal(t, 2, id.Int())
	for _, bad := range []int{-1, 0, 1, math.MaxInt32 + 1} {
		_, err := NewCustomFolderID(bad)
		assert.Error(t, err, bad)
	}
}
