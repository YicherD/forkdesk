package term

import "testing"

func TestSplitAndQuote(t *testing.T) {
	got := Split(`powershell.exe -NoLogo -Command "Write-Host 'hello world'"`)
	want := []string{"powershell.exe", "-NoLogo", "-Command", "Write-Host 'hello world'"}
	if len(got) != len(want) {
		t.Fatalf("Split = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("arg %d = %q, want %q", i, got[i], want[i])
		}
	}
	if q := Quote(`C:\Program Files\pwsh.exe`); q != `"C:\Program Files\pwsh.exe"` {
		t.Errorf("Quote = %q", q)
	}
	if q := Quote("plain"); q != "plain" {
		t.Errorf("Quote = %q", q)
	}
}
