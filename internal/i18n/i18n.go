// Package i18n translates what people read.
//
// The code says everything in English, and that English is also what a text is looked up
// by. One that has no translation simply stays English. A test finds those.
package i18n

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"go.mau.fi/util/l10n"
)

// Languages are the ones to choose from.
var Languages = []string{"en", "pl"}

var inPolish atomic.Bool

// Set chooses the language of everything from here on.
func Set(language string) { inPolish.Store(language == "pl") }

// Language is the chosen one.
func Language() string {
	if inPolish.Load() {
		return "pl"
	}
	return "en"
}

func translate(english string) string {
	if inPolish.Load() {
		if text, ok := polish[english]; ok {
			return text
		}
	}
	return english
}

// T gives a text in the chosen language, with arguments filled in as fmt.Sprintf does.
func T(english string, args ...any) string {
	if len(args) == 0 {
		return translate(english)
	}
	return fmt.Sprintf(translate(english), args...)
}

// N marks a text that is given to T later on, so that the test sees it.
func N(english string) string { return english }

// Error is for errors that are declared once. Its text is looked up when it is read.
type Error string

func (e Error) Error() string { return translate(string(e)) }

// Errorf is fmt.Errorf in the chosen language.
func Errorf(english string, args ...any) error { return fmt.Errorf(translate(english), args...) }

// Plain writes a word without capitals and accents, the way people type on a phone.
func Plain(word string) string { return plain.Replace(strings.ToLower(word)) }

var plain = strings.NewReplacer("ą", "a", "ć", "c", "ę", "e", "ł", "l", "ń", "n", "ó", "o", "ś", "s", "ź", "z", "ż", "z")

// DayAndTime is for a moment that wasn't today.
func DayAndTime(at time.Time) string {
	if !inPolish.Load() {
		return at.Format("Mon 2 Jan 15:04")
	}
	return fmt.Sprintf("%s %d %s %s", polishDays[at.Weekday()], at.Day(), polishMonths[at.Month()-1], at.Format("15:04"))
}

// Message is for the texts of a network's login steps, which the libraries give a key.
func Message(m l10n.Message) string {
	if !inPolish.Load() {
		return m.Text
	}
	text, ok := polishLogin[m.Key]
	if forms, plural := polishLoginPlural[m.Key]; plural {
		for _, value := range m.Params {
			if count, isCount := value.(int64); isCount {
				text, ok = forms[pluralForm(count)], true
			}
		}
	}
	if !ok {
		return Library(m.Text)
	}
	return placeholder.ReplaceAllStringFunc(text, func(name string) string {
		switch value := m.Params[strings.Trim(name, "{}")].(type) {
		case nil:
			return name
		case l10n.Message:
			return Message(value)
		default:
			return fmt.Sprint(value)
		}
	})
}

var placeholder = regexp.MustCompile(`\{[a-z][a-z0-9_]*\}`) // as in l10n

// pluralForm picks one of the three that Polish has: 1 próba, 2 próby, 5 prób.
func pluralForm(count int64) int {
	switch {
	case count == 1:
		return 0
	case count%10 >= 2 && count%10 <= 4 && (count%100 < 12 || count%100 > 14):
		return 1
	}
	return 2
}

// Library is for the errors that the libraries write. One can come at the end of a longer
// text. What isn't known stays as it is.
func Library(english string) string {
	text := Notice(english)
	if text != english || !inPolish.Load() {
		return text
	}
	for _, end := range libraryErrors {
		if before, ok := strings.CutSuffix(english, ": "+end); ok {
			return before + ": " + polishLibrary[end]
		}
	}
	return english
}

// Notice is for what the libraries put into a chat themselves. It only takes a whole text.
func Notice(english string) string {
	if !inPolish.Load() {
		return english
	}
	if text, ok := polishLibrary[english]; ok {
		return text
	}
	for _, p := range libraryPatterns {
		if found := p.english.FindStringSubmatch(english); found != nil {
			text := p.polish
			for _, value := range found[1:] {
				if known, ok := polishLibrary[value]; ok {
					value = known
				}
				text = strings.Replace(text, gap, value, 1)
			}
			return text
		}
	}
	return english
}

// gap stands for a part of a library's text that differs each time.
const gap = "{}"

type pattern struct {
	english *regexp.Regexp
	polish  string
}

var libraryPatterns, libraryErrors = func() (patterns []pattern, errors []string) {
	for english, text := range polishLibrary {
		if strings.Contains(english, gap) {
			expr := "(?s)^" + strings.ReplaceAll(regexp.QuoteMeta(english), regexp.QuoteMeta(gap), "(.+?)") + "$"
			patterns = append(patterns, pattern{regexp.MustCompile(expr), text})
		} else {
			errors = append(errors, english)
		}
	}
	// The longest first, as one text can end with another.
	slices.SortFunc(patterns, func(a, b pattern) int { return len(b.english.String()) - len(a.english.String()) })
	slices.SortFunc(errors, func(a, b string) int { return len(b) - len(a) })
	return patterns, errors
}()
