package payments

import "testing"

func TestMonnifyAmountMinor(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  int64
		bad   bool
	}{
		{"5000.00", 500000, false}, {"10.1", 1010, false}, {"0.01", 1, false}, {"15", 1500, false},
		{"1.001", 0, true}, {"-1", 0, true}, {"1e3", 0, true}, {"1.", 0, true}, {"92233720368547759", 0, true},
	} {
		got, err := monnifyAmountMinor(tc.input)
		if (err != nil) != tc.bad || (!tc.bad && got != tc.want) {
			t.Errorf("%q: got %d, error %v", tc.input, got, err)
		}
	}
}
