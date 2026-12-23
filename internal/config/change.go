package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"only-signal/internal/i18n"
)

// Change edits the settings in the file they came from. Only the lines that differ are
// touched, as the rest is full of comments. The file may have been edited since the
// bridge started, so what it says now is what counts.
func (c *Config) Change(edit func(*Config)) error {
	raw, err := os.ReadFile(c.File)
	if err != nil {
		return err
	}
	before, err := Parse(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", c.File, err)
	}
	after := *before
	after.Networks = slices.Clone(before.Networks)
	edit(&after)

	text := string(raw)
	if after.Language != before.Language {
		text = setValue(text, "language", after.Language)
	}
	if after.KeepMessagesDays != before.KeepMessagesDays {
		text = setValue(text, "keep_messages_days", strconv.Itoa(after.KeepMessagesDays))
	}
	if after.TelegramAPIID != before.TelegramAPIID {
		text = setValue(text, "telegram_api_id", strconv.Itoa(after.TelegramAPIID))
	}
	if after.TelegramAPIHash != before.TelegramAPIHash {
		text = setValue(text, "telegram_api_hash", strconv.Quote(after.TelegramAPIHash))
	}
	// People write lists in different ways. One that doesn't fit gives something else than
	// what was asked for, or no valid file at all.
	for _, add := range []func(text, name string) string{uncomment, addLine, addInBrackets} {
		changed := text
		for _, name := range after.Networks {
			if !slices.Contains(before.Networks, name) {
				changed = add(changed, name)
			}
		}
		if got, err := Parse([]byte(changed)); err == nil && same(*got, after) {
			if err = replace(c.File, changed); err != nil {
				return i18n.Errorf("the settings file can't be changed: %w", err)
			}
			return nil
		}
	}
	return i18n.Errorf("the settings file is written in a way I can't change. Do it by hand, then restart only-signal: %s", c.File)
}

// same compares settings, except for the order of the networks.
func same(a, b Config) bool {
	a.Networks, b.Networks = slices.Sorted(slices.Values(a.Networks)), slices.Sorted(slices.Values(b.Networks))
	return reflect.DeepEqual(a, b)
}

// setValue changes a "key: value" line, and keeps a comment behind it.
func setValue(text, key, value string) string {
	line := regexp.MustCompile(`(?m)^` + key + `:[ \t]*(?:"[^"\n]*"|'[^'\n]*'|[^#\s][^#\n]*?)?([ \t]*(?:#[^\n]*)?\r?)$`)
	if at := line.FindStringSubmatchIndex(text); at != nil {
		return text[:at[0]] + key + ": " + value + text[at[2]:]
	}
	return endLine(text) + key + ": " + value + "\n"
}

// uncomment uses the line that the example has for a network that is off.
func uncomment(text, name string) string {
	line := regexp.MustCompile(`(?m)^([ \t]*)#[ \t]*-[ \t]+` + name + `\b`)
	at := line.FindStringSubmatchIndex(text)
	if at == nil {
		return addLine(text, name)
	}
	return text[:at[3]] + "- " + name + text[at[1]:]
}

// addLine puts a network below the last one in the list.
func addLine(text, name string) string {
	lines := strings.SplitAfter(text, "\n")
	last, indent, inList := -1, "  ", false
	for i, line := range lines {
		switch content := strings.TrimSpace(line); {
		case strings.HasPrefix(line, "networks:"):
			last, inList = i, true
		case !inList || content == "" || content[0] == '#':
		case content[0] == '-':
			last, indent = i, line[:strings.IndexByte(line, '-')]
		default:
			inList = false
		}
	}
	if last < 0 {
		return text
	}
	lines[last] = endLine(lines[last]) + indent + "- " + name + "\n"
	return strings.Join(lines, "")
}

// addInBrackets is for a list such as [whatsapp, messenger].
func addInBrackets(text, name string) string {
	return regexp.MustCompile(`(?m)^(networks:[ \t]*\[[^\]\n]*?)([ \t]*\])`).ReplaceAllString(text, "${1}, "+name+"${2}")
}

func endLine(text string) string {
	if text == "" || strings.HasSuffix(text, "\n") {
		return text
	}
	return text + "\n"
}

// replace swaps the file in one go, so that a power cut can't leave half of it.
func replace(path, text string) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*") // only readable by this user
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(text)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
