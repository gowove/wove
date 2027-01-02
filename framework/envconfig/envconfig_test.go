package envconfig

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

type level string

func TestSetters(t *testing.T) {
	var (
		s   level
		b   bool
		i   int16
		u   uint8
		f   float64
		d   time.Duration
		l   []string
		ip  netip.Addr
		err error
	)
	ok := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ok(String(&s, "debug"))
	ok(Bool(&b, "true"))
	ok(Int(&i, " -12 ", 16))
	ok(Uint(&u, "255", 8))
	ok(Float(&f, "1.5", 64))
	ok(Duration(&d, "1m30s"))
	ok(Strings(&l, "a, b,c"))
	ok(Text(&ip, "127.0.0.1"))
	if s != "debug" || !b || i != -12 || u != 255 || f != 1.5 || d != 90*time.Second || strings.Join(l, "|") != "a|b|c" || ip.String() != "127.0.0.1" {
		t.Errorf("got %v %v %v %v %v %v %v %v", s, b, i, u, f, d, l, ip)
	}
	ok(Strings(&l, " "))
	if l != nil {
		t.Errorf("an empty list: %v", l)
	}
	for name, e := range map[string]error{
		"bool": Bool(&b, "maybe"), "int": Int(&i, "40000", 16), "uint": Uint(&u, "-1", 8),
		"float": Float(&f, "x", 64), "duration": Duration(&d, "5"), "text": Text(&ip, "nope"),
	} {
		if e == nil {
			t.Errorf("%s: a bad value must fail", name)
		}
	}
	if !Zero(0) || Zero("x") || !Empty([]int{}) || Empty([]int{1}) {
		t.Error("Zero and Empty")
	}
	err = Invalid("Config.Port", "WOVE_PORT", "abc", Int(&i, "abc", 16))
	if want := `config field Config.Port: WOVE_PORT="abc" isn't a whole number that fits in 16 bits`; err.Error() != want {
		t.Errorf("%q", err)
	}
	if !strings.Contains(Missing("Config.A", "WOVE_A").Error(), "set WOVE_A") || !strings.Contains(SecretDefault("Config.A", "WOVE_A").Error(), "secret") {
		t.Error("messages")
	}
}
