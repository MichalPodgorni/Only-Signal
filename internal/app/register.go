package app

import (
	"errors"
	"regexp"
	"strings"
	"unicode"

	"only-signal/internal/i18n"
	"only-signal/internal/signalcli"
)

var fullNumber = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

// cleanNumber accepts a phone number the way people write it.
func cleanNumber(typed string) (string, error) {
	number := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune("()-./", r) {
			return -1
		}
		return r
	}, typed)
	if rest, ok := strings.CutPrefix(number, "00"); ok {
		number = "+" + rest
	}
	if !fullNumber.MatchString(number) {
		return "", i18n.Error("write the phone number with + and the country code, such as +48 123 456 789")
	}
	return number, nil
}

// cleanCode accepts the code from the SMS, which is shown as 123-456.
func cleanCode(typed string) (string, error) {
	code := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' {
			return -1
		}
		return r
	}, typed)
	if len(code) != 6 || strings.Trim(code, "0123456789") != "" {
		return "", i18n.Error("the code has six digits, such as 123-456")
	}
	return code, nil
}

// registerError rewords what signal-cli says for its own command line. Anything it
// doesn't know is passed on as it is, and so are times and the number of tries left.
func registerError(err error) error {
	var rpc *signalcli.RPCError
	if !errors.As(err, &rpc) {
		return err
	}
	first, rest, _ := strings.Cut(rpc.Message, "\n")
	next := ""
	for line := range strings.Lines(rest) {
		if strings.HasPrefix(line, "Next ") {
			next = " " + i18n.Library(strings.TrimSpace(line)) + "."
		}
	}
	switch {
	case strings.HasPrefix(first, "Captcha required"):
		return errors.New(i18n.T("Signal wants a captcha first. Solve it, then paste the link behind \"Open Signal\".") + next)
	case strings.HasPrefix(first, "Invalid captcha"):
		return errors.New(i18n.T("Signal didn't accept the captcha. They only work once and for a short time: solve a new one and paste its link straight away.") + next)
	case strings.HasPrefix(first, "Rate limit"):
		return errors.New(i18n.T("Signal wants you to wait before trying again.") + next)
	case strings.Contains(first, "Before requesting voice verification"):
		return i18n.Error("ask for an SMS first, even if it can't arrive. Wait a minute, then ask for the call")
	case strings.Contains(first, "locked with a pin"):
		_, hours, _ := strings.Cut(first, "until reset: ")
		return i18n.Errorf("this number has a Signal PIN. Fill it in below the code, or wait until it expires, in hours: %s", hours)
	}
	return errors.New(i18n.Library(rpc.Message))
}
