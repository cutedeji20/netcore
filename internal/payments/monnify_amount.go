package payments

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// monnifyAmountMinor parses a decimal currency amount exactly, without a
// floating-point conversion that could round a payment into acceptance.
func monnifyAmountMinor(value string) (int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, errors.New("monnify: invalid amount")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, errors.New("monnify: invalid amount")
	}
	for _, c := range parts[0] {
		if c < '0' || c > '9' {
			return 0, errors.New("monnify: invalid amount")
		}
	}
	fraction := "00"
	if len(parts) == 2 {
		fraction = parts[1]
		if len(fraction) < 1 || len(fraction) > 2 {
			return 0, errors.New("monnify: invalid amount")
		}
		for _, c := range fraction {
			if c < '0' || c > '9' {
				return 0, errors.New("monnify: invalid amount")
			}
		}
		if len(fraction) == 1 {
			fraction += "0"
		}
	}
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole > (math.MaxInt64-99)/100 {
		return 0, errors.New("monnify: amount out of range")
	}
	cents, _ := strconv.ParseInt(fraction, 10, 64)
	return whole*100 + cents, nil
}
