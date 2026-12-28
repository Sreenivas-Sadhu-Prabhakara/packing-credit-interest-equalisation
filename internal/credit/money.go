package credit

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Every amount in this package is an int64 count of MINOR UNITS: paise for
// rupees, cents for dollars, hundredths of whatever currency an order is in.
// Rates are basis points (hundredths of a per cent). Nothing touches a float.

// MaxMinor bounds every amount: 1,00,00,00,000 major units (Rs 100 crore x 10),
// far above any packing-credit drawing, and small enough that no product below
// can overflow on its way into big.Int.
const MaxMinor int64 = 1_000_000_000_00

var (
	plainDigits = regexp.MustCompile(`^[0-9]+$`)
	// 1,00,000 or 12,34,56,789: the Indian grouping, three digits at the right and twos above.
	indianGroups = regexp.MustCompile(`^[0-9]{1,2}(,[0-9]{2})*,[0-9]{3}$`)
	// 100,000 or 1,234,567: the international grouping.
	intlGroups = regexp.MustCompile(`^[0-9]{1,3}(,[0-9]{3})+$`)
)

// wholePart reads the digits before any decimal point. A comma is accepted only
// as a well-formed thousands separator: "1,5" and "1,00,00" are refused, never
// read as 15 or 10000.
func wholePart(raw, typed string) (int64, error) {
	if raw == "" {
		return 0, fmt.Errorf("%q has no digits before the decimal point", typed)
	}
	if strings.Contains(raw, ",") {
		if !indianGroups.MatchString(raw) && !intlGroups.MatchString(raw) {
			return 0, fmt.Errorf("%q: a comma is accepted only between groups of digits, as in 1,00,000 or 100,000 (use a full stop for paise or cents)", typed)
		}
		raw = strings.ReplaceAll(raw, ",", "")
	}
	if !plainDigits.MatchString(raw) {
		return 0, fmt.Errorf("%q is not a number", typed)
	}
	if len(raw) > 15 {
		return 0, fmt.Errorf("%q is too large", typed)
	}
	return strconv.ParseInt(raw, 10, 64)
}

// ParseAmount reads an amount typed in major units with up to two decimals into
// minor units. Empty is an error: an amount that was not typed is not zero.
// A currency label in front ("Rs", "Rs.", "INR", "USD", "$", "₹") is allowed.
func ParseAmount(typed string) (int64, error) {
	s := strings.TrimSpace(typed)
	for _, prefix := range []string{"₹", "Rs.", "Rs", "INR", "USD", "EUR", "GBP", "$", "€", "£"} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
			break
		}
	}
	if s == "" {
		return 0, fmt.Errorf("no amount was typed")
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("%q: an amount cannot be negative here", typed)
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	n, err := wholePart(whole, typed)
	if err != nil {
		return 0, err
	}
	var minor int64
	if hasPoint {
		if frac == "" || len(frac) > 2 || !plainDigits.MatchString(frac) {
			return 0, fmt.Errorf("%q: give at most two digits after the full stop", typed)
		}
		if len(frac) == 1 {
			frac += "0"
		}
		minor, _ = strconv.ParseInt(frac, 10, 64)
	}
	total := n*100 + minor
	if total > MaxMinor {
		return 0, fmt.Errorf("%q is larger than this tool accepts", typed)
	}
	return total, nil
}

// ParseBP reads a percentage such as "10", "2.75" or "2.75%" into basis points.
func ParseBP(typed string) (int64, error) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(typed), "%"))
	if s == "" {
		return 0, fmt.Errorf("no percentage was typed")
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	if !plainDigits.MatchString(whole) || len(whole) > 3 {
		return 0, fmt.Errorf("%q is not a percentage", typed)
	}
	n, _ := strconv.ParseInt(whole, 10, 64)
	var hundredths int64
	if hasPoint {
		if frac == "" || len(frac) > 2 || !plainDigits.MatchString(frac) {
			return 0, fmt.Errorf("%q: give at most two decimal places", typed)
		}
		if len(frac) == 1 {
			frac += "0"
		}
		hundredths, _ = strconv.ParseInt(frac, 10, 64)
	}
	bp := n*100 + hundredths
	if bp > 10000 {
		return 0, fmt.Errorf("%q is more than 100%%", typed)
	}
	return bp, nil
}

// divHalfUp divides a non-negative numerator by a positive denominator, half
// a minor unit going up.
func divHalfUp(n *big.Int, d int64) int64 {
	q := new(big.Int).Mul(n, big.NewInt(2))
	q.Add(q, big.NewInt(d))
	q.Quo(q, big.NewInt(2*d))
	return q.Int64()
}

// FormatAmount prints minor units with Indian grouping and two decimals,
// prefixed by the currency code: "INR 1,23,456.78", "USD 1,23,456.78".
func FormatAmount(minor int64, currency string) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	return fmt.Sprintf("%s%s %s.%02d", sign, currency, groupIndian(minor/100), minor%100)
}

func groupIndian(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	head, tail := s[:len(s)-3], s[len(s)-3:]
	var parts []string
	for len(head) > 2 {
		parts = append([]string{head[len(head)-2:]}, parts...)
		head = head[:len(head)-2]
	}
	parts = append([]string{head}, parts...)
	return strings.Join(parts, ",") + "," + tail
}

// FormatBP prints basis points as "2.75%" or "10%".
func FormatBP(bp int64) string {
	if bp%100 == 0 {
		return fmt.Sprintf("%d%%", bp/100)
	}
	return strings.TrimRight(fmt.Sprintf("%d.%02d", bp/100, bp%100), "0") + "%"
}

// Key folds case, spaces and punctuation so "PO-123", "po 123" and "PO123"
// are recognised as the same reference.
func Key(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
}
