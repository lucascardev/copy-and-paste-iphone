package wifi

import "testing"

func TestFormatAndParseQR(t *testing.T) {
	qr := FormatQR("My;Home:WiFi", `p@ss\word;1`, "WPA")
	creds, ok := ParseQR(qr)
	if !ok {
		t.Fatalf("ParseQR failed for %q", qr)
	}
	if creds.SSID != "My;Home:WiFi" {
		t.Fatalf("SSID = %q, want %q", creds.SSID, "My;Home:WiFi")
	}
	if creds.Password != `p@ss\word;1` {
		t.Fatalf("Password = %q, want %q", creds.Password, `p@ss\word;1`)
	}
	if creds.Security != "WPA" {
		t.Fatalf("Security = %q, want WPA", creds.Security)
	}
}
