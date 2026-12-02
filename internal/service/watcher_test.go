package service

import "testing"

func TestParseNmcliOutput(t *testing.T) {
	sample := `no:Cafe_WiFi:wlan0
yes:KT_starbucks:wlan0
no:Other\:Net:wlan0
yes:My\:Home\:WiFi:wlp2s0
yes::wlan1
`
	got := parseNmcliOutput(sample)
	if len(got) != 2 {
		t.Fatalf("expected 2 active interfaces, got %d: %+v", len(got), got)
	}
	if got[0].Name != "wlan0" || got[0].SSID != "KT_starbucks" {
		t.Fatalf("unexpected first interface: %+v", got[0])
	}
	if got[1].Name != "wlp2s0" || got[1].SSID != "My:Home:WiFi" {
		t.Fatalf("unexpected second interface: %+v", got[1])
	}
}

func TestParseIwLinkOutput(t *testing.T) {
	sample := `Connected to 11:22:33:44:55:66 (on wlan0)
	SSID: KT_starbucks_Secure
	freq: 5180
	signal: -55 dBm
`
	if got := parseIwLinkOutput(sample); got != "KT_starbucks_Secure" {
		t.Fatalf("parseIwLinkOutput() = %q, want KT_starbucks_Secure", got)
	}
	if got := parseIwLinkOutput("Not connected.\n"); got != "" {
		t.Fatalf("expected empty SSID for disconnected output, got %q", got)
	}
}
