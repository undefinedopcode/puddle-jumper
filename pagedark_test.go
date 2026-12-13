package main

import (
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

// Pages are told the app is dark when its theme is, light when it's light.
func TestPageDarkFollowsTheme(t *testing.T) {
	dark, light := zp.DarkTheme, zp.LightTheme
	if !pageDark(&dark) || pageDark(&light) || pageDark(nil) {
		t.Errorf("dark %v light %v nil %v", pageDark(&dark), pageDark(&light), pageDark(nil))
	}
}
