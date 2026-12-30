package update

import "strings"

// Compare orders two Debian versions like dpkg does ("~" sorts before the end).
// Epochs are not used by this package.
func Compare(a, b string) int {
	order := func(s string) int {
		switch {
		case s == "" || isDigit(s[0]):
			return 0
		case s[0] == '~':
			return -1
		case s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z':
			return int(s[0])
		}
		return int(s[0]) + 256
	}
	number := func(s string) (n, rest string) {
		i := 0
		for i < len(s) && isDigit(s[i]) {
			i++
		}
		return strings.TrimLeft(s[:i], "0"), s[i:]
	}
	for a != "" || b != "" {
		for a != "" && !isDigit(a[0]) || b != "" && !isDigit(b[0]) {
			if x, y := order(a), order(b); x != y {
				return sign(x - y)
			}
			a, b = a[1:], b[1:]
		}
		var x, y string
		x, a = number(a)
		y, b = number(b)
		if len(x) != len(y) {
			return sign(len(x) - len(y))
		}
		if c := strings.Compare(x, y); c != 0 {
			return c
		}
	}
	return 0
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// IsTest tells whether a version comes from the test channel.
func IsTest(version string) bool { return strings.Contains(version, "~test") }

// versionOfTag turns v1.2.0-test.3 or v1.2.0.test.3 into 1.2.0~test.3.
func versionOfTag(tag string) string {
	v := strings.TrimPrefix(tag, "v")
	for _, sep := range []string{"-test", ".test", "_test"} {
		v = strings.Replace(v, sep, "~test", 1)
	}
	return v
}

// Allowed tells whether going from current to next is an update. Going back is
// only allowed when a test version returns to the production channel.
func Allowed(current, next, channel string) (ok, downgrade bool) {
	switch Compare(next, current) {
	case 1:
		return true, false
	case -1:
		if channel == Production && IsTest(current) && !IsTest(next) {
			return true, true
		}
	}
	return false, false
}
