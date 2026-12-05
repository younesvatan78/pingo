package main

import "testing"

func TestParseLink(t *testing.T) {
	sub := "https://sub.example.com/s/abc?token=1&x=2"
	for in, want := range map[string]string{
		"pingo://import/" + sub:                                                                 sub,
		"pingo://import/https%3A%2F%2Fsub.example.com%2Fs%2Fabc":                                "https://sub.example.com/s/abc",
		"PINGO://Import/" + sub + "#My%20sub":                                                   sub + "#My%20sub",
		"pingo://install-config?url=https%3A%2F%2Fsub.example.com%2Fs%3Ftoken%3D1%26x%3D2#Name": "https://sub.example.com/s?token=1&x=2",
		"pingo://add?url=vless%3A%2F%2Fuuid%40203.0.113.7%3A443%3Fsecurity%3Dreality%23S":       "vless://uuid@203.0.113.7:443?security=reality#S",
		"pingo://import/vless://uuid@203.0.113.7:443?type=tcp#S":                                "vless://uuid@203.0.113.7:443?type=tcp#S",
		"pingo://import/file:///etc/passwd":                                                     "",
		"pingo://import/javascript:alert(1)":                                                    "",
		"pingo://install-config?url=ftp%3A%2F%2Fx":                                              "",
		"pingo://connect?url=https%3A%2F%2Fx.com":                                               "",
		"pingo://import/https://a.com/%0Avless://x":                                             "https://a.com/%0Avless://x", // stays one URL
		"pingo://import/https%3A%2F%2Fa.com%2F%0Avless%3A%2F%2Fx":                               "",
		"https://example.com":                                                                   "",
		"pingo://":                                                                              "",
		"pingo://import/":                                                                       "",
	} {
		if got := parseLink(in); got != want {
			t.Errorf("parseLink(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLinkFromArgs(t *testing.T) {
	if got := linkFromArgs([]string{`C:\Program Files\Pingo\Pingo.exe`, "pingo://import/https://a.com/s"}); got != "https://a.com/s" {
		t.Fatalf("got %q", got)
	}
	if got := linkFromArgs([]string{"pingo", "--flag"}); got != "" {
		t.Fatalf("got %q", got)
	}
}
