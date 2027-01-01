package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/gum/v2/filter"
	"charm.land/gum/v2/style"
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
	options := filter.Options{
		Options:          prioritizeModel(models, current),
		Indicator:        "•",
		IndicatorStyle:   gumStyle("212"),
		Limit:            1,
		ShowHelp:         true,
		Strict:           true,
		Fuzzy:            true,
		FuzzySort:        true,
		Sort:             true,
		Height:           10,
		Prompt:           "> ",
		PromptStyle:      gumStyle("240"),
		Placeholder:      "Filter...",
		PlaceholderStyle: gumStyle("240"),
		HeaderStyle:      gumStyle("99"),
		TextStyle:        gumStyle(""),
		CursorTextStyle:  gumStyle("212"),
		MatchStyle:       gumStyle("212"),
		InputDelimiter:   "\n",
		OutputDelimiter:  "\n",
		Padding:          "0 0",
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", fmt.Errorf("无法打开模型选择: %w", err)
	}
	previous := os.Stdout
	os.Stdout = writer
	runErr := options.Run()
	os.Stdout = previous
	_ = writer.Close()
	body, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if runErr != nil {
		if errors.Is(runErr, tea.ErrInterrupted) || strings.Contains(runErr.Error(), "nothing selected") {
			return "", context.Canceled
		}
		return "", fmt.Errorf("无法打开模型选择: %w", runErr)
	}
	if readErr != nil {
		return "", fmt.Errorf("无法打开模型选择: %w", readErr)
	}
	chosen := strings.TrimSpace(string(body))
	if chosen == "" {
		return "", context.Canceled
	}
	return chosen, nil
}
