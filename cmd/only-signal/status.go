package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"only-signal/internal/app"
	"only-signal/internal/config"
	"only-signal/internal/i18n"
)

// report is what "status" prints. It leaves out phone numbers, account names and the
// pairing code, so that it can go into a log or a bug report.
type report struct {
	Running  bool            `json:"running"`
	OK       bool            `json:"ok"`
	Signal   string          `json:"signal"` // ok, or what needs doing
	Networks []networkReport `json:"networks"`
}

type networkReport struct {
	Name      string `json:"name"`
	Linked    bool   `json:"linked"` // an account was connected at some point
	Connected bool   `json:"connected"`
	Failed    bool   `json:"failed"` // it could not be started
	Text      string `json:"text"`
}

var errUnhealthy = i18n.Error("something needs your attention. Open the control panel with: only-signal open")

func makeReport(st *app.State) report {
	r := report{Running: true, Signal: "ok", Networks: []networkReport{}}
	switch {
	case st.SignalError != "":
		r.Signal = i18n.T("signal-cli isn't running: %s", st.SignalError)
	case st.AccountAway:
		r.Signal = i18n.T("on hold: the bot's Signal account can't be reached. That's normal without an internet connection, and it keeps trying")
	case !st.HasAccount:
		r.Signal = i18n.T("not set up: the bot has no Signal account yet")
	case !st.Paired:
		r.Signal = i18n.T("not set up: your own Signal isn't paired yet")
	case st.Blocked == "captcha":
		r.Signal = i18n.T("on hold: Signal wants a captcha")
	case st.Blocked == "identity":
		r.Signal = i18n.T("on hold: your safety number changed")
	}
	r.OK = r.Signal == "ok"
	for _, n := range st.Networks {
		r.Networks = append(r.Networks, networkReport{n.Name, n.LoggedIn, n.Status.Connected, n.Status.Failed, n.Status.Text})
		// One that was never connected is a choice, not a fault.
		r.OK = r.OK && !n.Status.Failed && (n.Status.Connected || !n.LoggedIn)
	}
	return r
}

// printStatus fails if something is wrong, so that scripts can use the exit code.
func printStatus(cfg *config.Config, asJSON bool, out io.Writer) error {
	var r report
	p, err := connectPanel(cfg)
	if err == nil {
		var st app.State
		if err = p.call(http.MethodGet, "/api/state", nil, &st); err != nil {
			return i18n.Errorf("could not read the status: %w", err)
		}
		r = makeReport(&st)
	} else if errors.Is(err, app.ErrNotRunning) {
		r = report{Signal: i18n.T("unknown"), Networks: []networkReport{}}
	} else {
		return err
	}
	if asJSON {
		if jsonErr := json.NewEncoder(out).Encode(r); jsonErr != nil {
			return jsonErr
		}
	} else if r.Running {
		fmt.Fprintln(out, "Signal:", r.Signal)
		for _, n := range r.Networks {
			fmt.Fprintf(out, "%s: %s\n", n.Name, n.Text)
		}
	}
	if err == nil && !r.OK {
		err = errUnhealthy
	}
	return err
}
