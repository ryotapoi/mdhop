package core

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

var ErrRelativeDateOutOfRange = errors.New("relative date is outside the year range 0000 to 9999")

const maxRelativeDateYear = 9999

func ExpandRelativeDate(token string, now time.Time) (string, error) {
	const prefix = "today"
	if token == prefix {
		return formatRelativeDate(now)
	}
	rest, found := strings.CutPrefix(token, prefix)
	if !found || len(rest) < 3 {
		return "", nil
	}
	sign := rest[0]
	if sign != '+' && sign != '-' {
		return "", nil
	}
	var years, months, days int
	switch rest[len(rest)-1] {
	case 'd':
		days = 1
	case 'w':
		days = 7
	case 'm':
		months = 1
	case 'y':
		years = 1
	default:
		return "", nil
	}
	numStr := rest[1 : len(rest)-1]
	n, err := strconv.Atoi(numStr)
	if err != nil {
		if isDigits(strings.TrimPrefix(numStr, "+")) {
			return "", ErrRelativeDateOutOfRange
		}
		return "", nil
	}
	if n < 0 {
		return "", nil
	}
	const maxOffsetMagnitude = (maxRelativeDateYear + 1) * 366
	if n > maxOffsetMagnitude {
		return "", ErrRelativeDateOutOfRange
	}
	if sign == '-' {
		n = -n
	}
	return formatRelativeDate(now.AddDate(n*years, n*months, n*days))
}

func formatRelativeDate(t time.Time) (string, error) {
	if year := t.Year(); year < 0 || year > maxRelativeDateYear {
		return "", ErrRelativeDateOutOfRange
	}
	return t.Format("2006-01-02"), nil
}
