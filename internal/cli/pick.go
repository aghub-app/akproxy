package cli

import (
	"errors"
	"io"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/gum/v2/filter"
	"charm.land/gum/v2/style"
	"akproxy/internal/desktop"
)

func gumStyle(foreground string) style.Styles {
	return style.Styles{
		Foreground: foreground,
		Border:     "none",
		Align:      "left",
		Margin:     "0 0",
		Padding:    "0 0",
	}
}

func prioritizeModel(models []string, current string) []string {
	out := make([]string, 0, len(models))
	if current != "" {
		for _, id := range models {
			if id == current {
				out = append(out, id)
				break
			}
		}
	}
	for _, id := range models {
		if id == current && len(out) > 0 {
			continue
		}
		out = append(out, id)
	}
	return out
}

// pickWithGum opens gum's fuzzy filter list with its default colors.
func pickWithGum(models []string, current string) (string, error) {
	return pickWithGumOptions(models, current, false)
}

var runGumFilter = func(opts filter.Options) error {
	return opts.Run()
}

func pickWithGumOptions(models []string, current string, noColor bool) (string, error) {
	if noColor {
		prev, existed := os.LookupEnv("NO_COLOR")
		_ = os.Setenv("NO_COLOR", "1")
		defer func() {
			if existed {
				_ = os.Setenv("NO_COLOR", prev)
			} else {
				_ = os.Unsetenv("NO_COLOR")
			}
		}()
	}
	colorOrEmpty := func(fg string) string {
		if noColor {
			return ""
		}
		return fg
	}
	options := filter.Options{
		Options:          prioritizeModel(models, current),
		Indicator:        "•",
		IndicatorStyle:   gumStyle(colorOrEmpty("212")),
		Limit:            1,
		ShowHelp:         true,
		Strict:           true,
		Fuzzy:            true,
		FuzzySort:        true,
		Sort:             true,
		Height:           10,
		Prompt:           "> ",
		PromptStyle:      gumStyle(colorOrEmpty("240")),
		Placeholder:      "Filter...",
		PlaceholderStyle: gumStyle(colorOrEmpty("240")),
		HeaderStyle:      gumStyle(colorOrEmpty("99")),
		TextStyle:        gumStyle(""),
		CursorTextStyle:  gumStyle(colorOrEmpty("212")),
		MatchStyle:       gumStyle(colorOrEmpty("212")),
		InputDelimiter:   "\n",
		OutputDelimiter:  "\n",
		Padding:          "0 0",
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", newCLIError(desktop.ErrCodeUnknown, OutcomeUnchanged, 1, "", nil, err)
	}
	previous := os.Stdout
	os.Stdout = writer
	runErr := runGumFilter(options)
	os.Stdout = previous
	_ = writer.Close()
	body, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if runErr != nil {
		if errors.Is(runErr, tea.ErrInterrupted) || strings.Contains(runErr.Error(), "nothing selected") {
			return "", interruptedError(runErr)
		}
		return "", newCLIError(desktop.ErrCodeUnknown, OutcomeUnchanged, 1, "", nil, runErr)
	}
	if readErr != nil {
		return "", newCLIError(desktop.ErrCodeUnknown, OutcomeUnchanged, 1, "", nil, readErr)
	}
	chosen := strings.TrimSpace(string(body))
	if chosen == "" {
		return "", interruptedError(nil)
	}
	return chosen, nil
}
