package voice

import "testing"

func TestShellQuote(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/app/downloads/a b.mp4", `"/app/downloads/a b.mp4"`},
		{`/app/downloads/From "Movie".mp4`, `"/app/downloads/From \"Movie\".mp4"`},
		{`/app/dir\sub/file.mp4`, `"/app/dir\\sub/file.mp4"`},
		{`/app/downloads/it's a song.mp3`, `"/app/downloads/it's a song.mp3"`},
	}
	for _, tc := range cases {
		if got := shellQuote(tc.in); got != tc.want {
			t.Errorf("shellQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
