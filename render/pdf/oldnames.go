package pdf

import (
	"strconv"
	"strings"
)

// Greek names of glyphs, in the order of their characters from 0x391 and
// 0x3b1 on. final sigma stands between rho and sigma.
var greekNames = [...]string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta", "theta", "iota", "kappa", "lambda", "mu",
	"nu", "xi", "omicron", "pi", "rho", "sigma1", "sigma", "tau", "upsilon", "phi", "chi", "psi", "omega"}

// Letters with an accent and a few that stand by themselves.
var greekMore = map[string]rune{
	"Alphatonos": 0x386, "Epsilontonos": 0x388, "Etatonos": 0x389, "Iotatonos": 0x38a, "Omicrontonos": 0x38c, "Upsilontonos": 0x38e,
	"Omegatonos": 0x38f, "iotadieresistonos": 0x390, "Iotadieresis": 0x3aa, "Upsilondieresis": 0x3ab, "alphatonos": 0x3ac,
	"epsilontonos": 0x3ad, "etatonos": 0x3ae, "iotatonos": 0x3af, "upsilondieresistonos": 0x3b0, "iotadieresis": 0x3ca,
	"upsilondieresis": 0x3cb, "omicrontonos": 0x3cc, "upsilontonos": 0x3cd, "omegatonos": 0x3ce, "theta1": 0x3d1, "Upsilon1": 0x3d2,
	"phi1": 0x3d5, "omega1": 0x3d6, "tonos": 0x384, "dieresistonos": 0x385, "anoteleia": 0x387,
}

// afiiNames are the numbers of the old Cyrillic names: from, to, and the
// character of the first.
var afiiNames = [...][3]int{
	{10017, 10022, 0x410}, {10023, 10023, 0x401}, {10024, 10049, 0x416}, {10050, 10050, 0x490}, {10051, 10061, 0x402}, {10062, 10062, 0x40e},
	{10065, 10070, 0x430}, {10071, 10071, 0x451}, {10072, 10097, 0x436}, {10098, 10098, 0x491}, {10099, 10109, 0x452}, {10110, 10110, 0x45e},
	{10145, 10145, 0x40f}, {10193, 10193, 0x45f}, {61352, 61352, 0x2116}, {208, 208, 0x2015},
}

// olderName reads the names of Greek and Cyrillic glyphs in older fonts.
func olderName(s string) (rune, bool) {
	if n, ok := strings.CutPrefix(s, "afii"); ok && len(n) == 5 {
		v, err := strconv.Atoi(n)
		for _, x := range afiiNames {
			if err == nil && v >= x[0] && v <= x[1] {
				return rune(x[2] + v - x[0]), true
			}
		}
		return 0, false
	}
	if r, ok := greekMore[s]; ok {
		return r, true
	}
	for i, n := range greekNames {
		if s == n {
			return rune(0x3b1 + i), true
		}
		if n != "sigma1" && s[1:] == n[1:] && s[0] == n[0]-'a'+'A' {
			return rune(0x391 + i), true
		}
	}
	return 0, false
}
