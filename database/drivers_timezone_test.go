package database

import "testing"

// PostgreSQL reads a bare offset as a POSIX zone, west of Greenwich
// positive; the configured offset means east, as on MySQL, so it is
// written as the POSIX zone with the reversed sign.
func TestPostgresTimezone(t *testing.T) {
	for in, want := range map[string]string{
		"+05:30":       "<+0530>-05:30",
		"-3":           "<-0300>+03:00",
		"+0200":        "<+0200>-02:00",
		"UTC":          "UTC",
		"Europe/Paris": "Europe/Paris",
	} {
		if got := postgresTimezone(in); got != want {
			t.Errorf("postgresTimezone(%q) = %q, want %q", in, got, want)
		}
	}
}
