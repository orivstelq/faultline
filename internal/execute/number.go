package execute

import (
	"strconv"
	"strings"
)

func numbersEqual(a, b string) bool {
	aDigits, aExponent, aShift := numberParts(a)
	bDigits, bExponent, bShift := numberParts(b)
	return aDigits == bDigits && (aDigits == "" || exponentDifference(aExponent, bExponent, bShift-aShift))
}

// numberParts removes insignificant zeroes and tracks their effect on the
// exponent separately, without expanding exponents into zero-filled numbers.
func numberParts(number string) (digits, exponent string, shift int) {
	negative := strings.HasPrefix(number, "-")
	if negative {
		number = number[1:]
	}
	if i := strings.IndexAny(number, "eE"); i >= 0 {
		number, exponent = number[:i], number[i+1:]
	}
	integer, fraction, _ := strings.Cut(number, ".")
	mantissa := strings.TrimLeft(integer+fraction, "0")
	digits = strings.TrimRight(mantissa, "0")
	shift = len(mantissa) - len(digits) - len(fraction)
	if negative && digits != "" {
		digits = "-" + digits
	}
	return digits, exponent, shift
}

func exponentMagnitude(exponent string) (string, bool) {
	negative := strings.HasPrefix(exponent, "-")
	if len(exponent) > 0 && (exponent[0] == '-' || exponent[0] == '+') {
		exponent = exponent[1:]
	}
	magnitude := strings.TrimLeft(exponent, "0")
	if magnitude == "" {
		return "0", false
	}
	return magnitude, negative
}

// The requested difference is bounded by the digit counts in two mantissas.
// Compare the exponent difference digit by digit without a magnitude limit.
func exponentDifference(a, b string, want int) bool {
	a, aNegative := exponentMagnitude(a)
	b, bNegative := exponentMagnitude(b)
	switch {
	case aNegative != bNegative:
		if aNegative {
			want = -want
		}
		x, xErr := strconv.Atoi(a)
		y, yErr := strconv.Atoi(b)
		return xErr == nil && yErr == nil && x <= want && y == want-x
	case aNegative:
		a, b = b, a
	}
	if want < 0 {
		a, b, want = b, a, -want
	}
	if len(a) < len(b) {
		return false
	}
	borrow := 0
	for i, j := len(a)-1, len(b)-1; i >= 0; i, j = i-1, j-1 {
		digit := int(a[i]-'0') - borrow
		if j >= 0 {
			digit -= int(b[j] - '0')
		}
		borrow = 0
		if digit < 0 {
			digit += 10
			borrow = 1
		}
		if digit != want%10 {
			return false
		}
		want /= 10
	}
	return want == 0 && borrow == 0
}
