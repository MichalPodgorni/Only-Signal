package i18n

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.mau.fi/util/l10n"
)

// inPolishFor makes the rest of a test speak Polish.
func inPolishFor(t *testing.T) {
	Set("pl")
	t.Cleanup(func() { Set("en") })
}

// verbs says which kind of value a format takes for each of its arguments.
func verbs(format string) map[int]string {
	found, next := map[int]string{}, 1
	for _, m := range regexp.MustCompile(`%(?:\[(\d+)\])?([-+ #0-9.]*[a-zA-Z%])`).FindAllStringSubmatch(format, -1) {
		if m[2] == "%" {
			continue
		}
		if m[1] != "" {
			next, _ = strconv.Atoi(m[1])
		}
		found[next] = m[2]
		next++
	}
	return found
}

// textsInCode are all texts in the program that go through this package.
func textsInCode(t *testing.T) map[string]bool {
	texts := map[string]bool{}
	files := token.NewFileSet()
	check := func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "i18n") {
			return err
		}
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			name := ""
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				if pkg, ok := fun.X.(*ast.Ident); ok && pkg.Name == "i18n" {
					name = fun.Sel.Name
				}
			case *ast.Ident:
				if fun.Name == "t" { // short for i18n.T in a long list
					name = "T"
				}
			}
			if name != "T" && name != "N" && name != "Error" && name != "Errorf" {
				return true
			}
			where := files.Position(call.Pos())
			literal, ok := call.Args[0].(*ast.BasicLit)
			if !ok {
				if name != "T" { // T also gets texts that N has marked
					t.Errorf("%s: %s needs a text in quotes", where, name)
				}
				return true
			}
			text, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			texts[text] = true
			if want := len(verbs(text)); name != "N" && want != len(call.Args)-1 {
				t.Errorf("%s: %d arguments for %q", where, len(call.Args)-1, text)
			}
			return true
		})
		return nil
	}
	for _, dir := range []string{"../../cmd", "../../internal"} {
		if err := filepath.WalkDir(dir, check); err != nil {
			t.Fatal(err)
		}
	}
	return texts
}

func TestEveryTextHasPolish(t *testing.T) {
	texts := textsInCode(t)
	if len(texts) < 100 {
		t.Fatalf("only found %d texts", len(texts))
	}
	for text := range texts {
		translated, ok := polish[text]
		if !ok {
			t.Errorf("no Polish for %q", text)
		} else if !maps.Equal(verbs(text), verbs(translated)) {
			t.Errorf("%q takes other arguments than %q", translated, text)
		}
	}
	for text := range polish {
		if !texts[text] {
			t.Errorf("not in use any more: %q", text)
		}
	}
}

// The panel has its own list, as it is a page of its own.
func TestEveryTextOfThePanelHasPolish(t *testing.T) {
	raw, err := os.ReadFile("../app/web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	code, list, ok := strings.Cut(string(raw), "const polish = {")
	list, rest, ended := strings.Cut(list, "\n};")
	if !ok || !ended {
		t.Fatal("the list of Polish texts is missing")
	}
	var translated map[string]string
	if err = json.Unmarshal([]byte("{"+list+"}"), &translated); err != nil {
		t.Fatal(err)
	}
	names := func(text string) map[string]bool {
		found := map[string]bool{}
		for _, name := range regexp.MustCompile(`\{\w+\}`).FindAllString(text, -1) {
			found[name] = true
		}
		return found
	}
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`\b(?:t|rich)\(("(?:[^"\\]|\\.)*")`).FindAllStringSubmatch(code+rest, -1) {
		var text string
		if err = json.Unmarshal([]byte(m[1]), &text); err != nil {
			t.Fatal(err)
		}
		used[text] = true
		if polish, ok := translated[text]; !ok {
			t.Errorf("no Polish for %q", text)
		} else if !maps.Equal(names(text), names(polish)) {
			t.Errorf("%q has other parts than %q", polish, text)
		}
	}
	if len(used) < 50 {
		t.Errorf("only found %d texts", len(used))
	}
	for text := range translated {
		if !used[text] {
			t.Errorf("not in use any more: %q", text)
		}
	}
}

func TestLanguages(t *testing.T) {
	sentinel := Error("nobody is in the Signal group")
	wrapped := func() error { return Errorf("could not create the Signal group: %w", sentinel) }
	if got := wrapped().Error(); got != "could not create the Signal group: nobody is in the Signal group" || Language() != "en" {
		t.Errorf("%q in %s", got, Language())
	}
	if got := T("Sent %s", "100%"); got != "Sent 100%" {
		t.Errorf("got %q", got)
	}
	day := time.Date(2026, 12, 6, 7, 5, 0, 0, time.Local)
	if got := DayAndTime(day); got != "Sun 6 Dec 07:05" {
		t.Errorf("got %q", got)
	}
	inPolishFor(t)
	if err := wrapped(); err.Error() != "nie udało się utworzyć grupy w Signalu: w grupie w Signalu nikogo nie ma" || !errors.Is(err, sentinel) {
		t.Errorf("got %q", err)
	}
	if got := T("Sent %s", "100%"); got != "Wysłano 100%" {
		t.Errorf("got %q", got)
	}
	if got := T("something new"); got != "something new" {
		t.Errorf("got %q", got)
	}
	if got := DayAndTime(day); got != "niedz. 6 gru 07:05" {
		t.Errorf("got %q", got)
	}
	if got := Plain("ZADZWOŃ"); got != "zadzwon" {
		t.Errorf("got %q", got)
	}
}

func TestLibraryTexts(t *testing.T) {
	const call, deadline = "Incoming call. Use the WhatsApp app to answer.", "failed to send: context deadline exceeded"
	if Library(call) != call || Library(deadline) != deadline {
		t.Error("changed the English")
	}
	inPolishFor(t)
	for in, want := range map[string]string{
		call:     "Połączenie przychodzące. Odbierzesz je w aplikacji WhatsApp.",
		deadline: "failed to send: trwało to zbyt długo",
		"Poll: Dinner?\n1. Pizza\n2. Sushi\nOpen the Telegram app to vote.": "Ankieta: Dinner?\n1. Pizza\n2. Sushi\nZagłosujesz w aplikacji Telegram.",
		"Failed to bridge media: context canceled":                          "Nie udało się przekazać pliku: przerwano",
		"no idea what this is":                                              "no idea what this is",
		"":                                                                  "",
	} {
		if got := Library(in); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
	// What somebody wrote isn't an error, even if it ends like one.
	if got := Notice("My modem says: connection refused"); got != "My modem says: connection refused" {
		t.Errorf("became %q", got)
	}
	for count, want := range map[int64]string{1: "1", 2: "2", 5: "5", 12: "12", 22: "22"} {
		got := Message(l10n.Message{Key: "mautrix-meta:login.step.instagram.auth_platform.resend_wait.instructions", Text: "English", Params: map[string]any{"seconds": count}})
		if !strings.Contains(got, want) || strings.Contains(got, "English") {
			t.Errorf("%d: %q", count, got)
		}
	}
	forms := map[int]string{0: "", 1: "", 2: ""}
	for count := range int64(200) {
		forms[pluralForm(count)] += fmt.Sprint(count, " ")
	}
	if forms[0] != "1 " || !strings.HasPrefix(forms[1], "2 3 4 22 23 24 32 ") || strings.Contains(forms[1], " 112 ") || !strings.Contains(forms[1], " 102 ") {
		t.Errorf("got %v", forms)
	}
}
