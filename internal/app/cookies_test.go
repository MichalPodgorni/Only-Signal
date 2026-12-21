package app

import "testing"

// Every way people commonly copy cookies. The values are made up.
func TestPastedCookies(t *testing.T) {
	wanted := []loginField{{ID: "xs"}, {ID: "c_user"}, {ID: "datr"}}
	for name, pasted := range map[string]string{
		"header":            `Cookie: datr=D-1_a; sb=zz; c_user=1000; xs=12%3Aab%3A2; presence=x`,
		"header value":      `c_user=1000; xs=12%3Aab%3A2; datr=D-1_a`,
		"curl":              `curl 'https://www.facebook.com/' -H 'User-Agent: x' -H 'Cookie: datr=D-1_a; c_user=1000; xs=12%3Aab%3A2' --compressed`,
		"curl, cmd":         `curl "https://www.facebook.com/" -b "datr=D-1_a; c_user=1000; xs=12%3Aab%3A2"`,
		"storage table":     "c_user\t1000\t.facebook.com\t/\nxs\t12%3Aab%3A2\t.facebook.com\t/\ndatr\tD-1_a\t.facebook.com\t/",
		"storage, Firefox":  "c_user:\"1000\"\nxs:\"12%3Aab%3A2\"\ndatr:\"D-1_a\"",
		"cookies.txt":       "# Netscape HTTP Cookie File\n.facebook.com\tTRUE\t/\tTRUE\t1800000000\tdatr\tD-1_a\n#HttpOnly_.facebook.com\tTRUE\t/\tTRUE\t1800000000\txs\t12%3Aab%3A2\n.facebook.com\tTRUE\t/\tTRUE\t1800000000\tc_user\t1000\n",
		"JSON list":         `[{"domain":".facebook.com","name":"xs","value":"12%3Aab%3A2"},{"value":"1000","name":"c_user"},{"name": "datr", "httpOnly": true, "value": "D-1_a"}]`,
		"JSON with a frame": `{"url":"https://www.facebook.com","cookies":[{"name":"xs","value":"12%3Aab%3A2"},{"name":"c_user","value":"1000"},{"name":"datr","value":"D-1_a"}]}`,
		"JSON object":       `{"xs": "12%3Aab%3A2", "c_user": "1000", "datr": "D-1_a"}`,
	} {
		got := parseCookies(pasted, wanted)
		if len(got) != 3 || got["xs"] != "12%3Aab%3A2" || got["c_user"] != "1000" || got["datr"] != "D-1_a" {
			t.Errorf("%s: %v", name, got)
		}
	}
	// Nothing that only looks similar may be taken for the real thing.
	for name, pasted := range map[string]string{
		"longer name": "my_xs=1; xsx=2; c_user_id=3", "nothing": "", "broken JSON": `[{"name":"xs","value":`, "only the name": "xs",
		"name with a dash or dot": "my-xs=1; my.c_user=2; __Secure-datr=3",
	} {
		if got := parseCookies(pasted, wanted); len(got) != 0 {
			t.Errorf("%s: %v", name, got)
		}
	}
}
