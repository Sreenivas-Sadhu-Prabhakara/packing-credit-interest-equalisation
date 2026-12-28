package credit

import (
	"fmt"
	"strings"
	"time"
)

// Day is a calendar day counted from 1 January 1970. Credit periods and
// interest are counted in whole days, so no clock time or time zone enters the
// arithmetic.
type Day int

// ParseDay reads yyyy-mm-dd. Empty is an error: a date that was not typed is
// not "today".
func ParseDay(s string) (Day, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("no date was given")
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a date written as yyyy-mm-dd", s)
	}
	return Day(t.Unix() / 86400), nil
}

// MustDay is for tests and the built-in rules.
func MustDay(s string) Day {
	d, err := ParseDay(s)
	if err != nil {
		panic(err)
	}
	return d
}

// Today is the machine's local calendar day, taken at the moment it is asked.
func Today() Day {
	y, m, d := time.Now().Date()
	return Day(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func (d Day) time() time.Time { return time.Unix(int64(d)*86400, 0).UTC() }

// String renders yyyy-mm-dd.
func (d Day) String() string { return d.time().Format("2006-01-02") }

// Human renders "2 January 2026".
func (d Day) Human() string { return d.time().Format("2 January 2006") }

// FY is the Indian financial year a day falls in, named by the calendar year it
// starts in: 2026 is 1 April 2026 to 31 March 2027.
func (d Day) FY() int {
	t := d.time()
	if t.Month() >= time.April {
		return t.Year()
	}
	return t.Year() - 1
}

// FYLabel renders 2026 as "2026-27".
func FYLabel(fy int) string { return fmt.Sprintf("%d-%02d", fy, (fy+1)%100) }

// Month renders the calendar month a day falls in as "2026-04".
func (d Day) Month() string { return d.time().Format("2006-01") }
