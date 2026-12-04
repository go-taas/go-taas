package nano

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"
)

// maxRawForTest is 2^128 - 1, computed here rather than copied from the
// package so the test does not trust the constant it checks.
func maxRawForTest() *big.Int {
	m := new(big.Int).Lsh(big.NewInt(1), 128)
	return m.Sub(m, big.NewInt(1))
}

// TestMaxRawIsUint128 pins MaxRaw to the 128-bit balance field of a
// Nano block.
func TestMaxRawIsUint128(t *testing.T) {
	require.Equal(t, maxRawForTest().String(), MaxRaw)
}

// TestParseXNOAcceptsLargestBalance checks that the largest amount a
// Nano block can carry still parses and round-trips.
func TestParseXNOAcceptsLargestBalance(t *testing.T) {
	a, err := ParseXNO("340282366.920938463463374607431768211455")
	require.NoError(t, err)
	require.Equal(t, maxRawForTest().String(), a.Raw().String())
	require.Equal(t, "340282366.920938463463374607431768211455", a.Format())
}

// TestParseXNORejectsAboveUint128 checks that an amount one raw above
// the ceiling, and whole amounts past it, are refused instead of
// producing a value no Nano block can carry.
func TestParseXNORejectsAboveUint128(t *testing.T) {
	for _, s := range []string{
		"340282366.920938463463374607431768211456", // MaxRaw + 1 raw
		"340282367",
		"1000000000",
		"99999999999999999999999999999999999999999",
	} {
		_, err := ParseXNO(s)
		require.ErrorIs(t, err, ErrOutOfRange, "parse %q", s)
	}
}

// TestParseXNOMalformedStillErrParse keeps the two failures apart: a
// malformed string is not reported as out of range.
func TestParseXNOMalformedStillErrParse(t *testing.T) {
	_, err := ParseXNO("1.2.3")
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrOutOfRange)
}

// TestFitsBlock covers amounts built from raw or by arithmetic, which do
// not pass through ParseXNO.
func TestFitsBlock(t *testing.T) {
	max := NewRaw(maxRawForTest())
	require.True(t, max.FitsBlock())
	require.True(t, Amount{}.FitsBlock())
	require.True(t, RawFromInt(1).FitsBlock())
	require.False(t, max.Add(RawFromInt(1)).FitsBlock())
	require.False(t, Amount{}.Sub(RawFromInt(1)).FitsBlock())
}
