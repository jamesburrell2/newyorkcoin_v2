package newyorkcoin

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseAmountIsExact(t *testing.T) {
	for in, want := range map[string]int64{
		"0": 0, "0.00000001": 1, "50.00000000": 5000000000, "88": 8800000000,
		"4723152165.20541288":  472315216520541288, // real payment, block 8440194
		"92233720368.54775807": 9223372036854775807,
	} {
		got, err := ParseAmount(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}
}

func TestParseAmountRejectsInvalid(t *testing.T) {
	for _, in := range []string{"", "-1", "1e8", "1.123456789", ".", "1.", "abc", "1.2.3", "92233720368.54775808", "+1"} {
		_, err := ParseAmount(in)
		require.Error(t, err, in)
	}
}
