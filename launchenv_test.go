package main

import "testing"

func TestMacLocale(t *testing.T) {
	has := func(p string) bool {
		return p == "/usr/share/locale/en_AU.UTF-8" || p == "/usr/share/locale/de_DE.UTF-8"
	}
	for apple, want := range map[string]string{
		"en_AU": "en_AU.UTF-8", "de_DE@currency=EUR": "de_DE.UTF-8", "xx_YY": "en_US.UTF-8", "": "en_US.UTF-8",
	} {
		if got := macLocale(apple, has); got != want {
			t.Errorf("%q: %q, want %q", apple, got, want)
		}
	}
}

func TestWithPackageDirs(t *testing.T) {
	dir := func(d string) bool { return d == "/opt/homebrew/bin" || d == "/usr/local/bin" }
	if got := withPackageDirs("/usr/bin:/bin:/usr/local/bin", dir); got != "/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin" {
		t.Fatal(got)
	}
	if got := withPackageDirs("", dir); got != "/opt/homebrew/bin:/usr/local/bin" {
		t.Fatal(got)
	}
}
