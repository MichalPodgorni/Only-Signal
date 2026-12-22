package main

import (
	"flag"
	"io"
	"testing"
)

// Options after the command used to be ignored without a word, so that
// "only-signal run --data /somewhere" ran with the usual folder.
func TestOptionsBeforeAndAfterTheCommand(t *testing.T) {
	for _, c := range []struct {
		args    []string
		command string
		data    string
		json    bool
		ok      bool
	}{
		{nil, defaultCommand, "usual", false, true},
		{[]string{"run"}, "run", "usual", false, true},
		{[]string{"--data", "/x", "run"}, "run", "/x", false, true},
		{[]string{"run", "--data", "/x"}, "run", "/x", false, true},
		{[]string{"status", "--json"}, "status", "usual", true, true},
		{[]string{"--data=/x", "status", "--json"}, "status", "/x", true, true},
		{[]string{"run", "--dta", "/x"}, "run", "usual", false, false},
		{[]string{"run", "/x"}, "run", "usual", false, false},
		{[]string{"tell"}, "tell", "usual", false, false},
	} {
		flags := flag.NewFlagSet("only-signal", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		data := flags.String("data", "usual", "")
		asJSON := flags.Bool("json", false, "")
		command, _, err := parse(flags, c.args)
		if command != c.command && c.ok || *data != c.data || *asJSON != c.json || (err == nil) != c.ok {
			t.Errorf("%q: command %q, data %q, json %v, %v", c.args, command, *data, *asJSON, err)
		}
	}
}
