package front

import "testing"

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"photo.jpg": "photo.jpg", "what?.pdf": "what_.pdf", `a/b\c:d`: "a_b_c_d",
		"..": "file", "name. ": "name", "zdjęcie.png": "zdjęcie.png",
		"holiday\u202egpj.exe": "holidaygpj.exe", "\u200bphoto\u2066.jpg": "photo.jpg",
	} {
		if got := safeName(in); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}
