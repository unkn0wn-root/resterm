package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"

	"github.com/unkn0wn-root/resterm/internal/cli"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/ui/openapiexplorer"
)

func runOpenAPIExplore(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := cli.NewSubcommandFlagSet("resterm", "openapi explore", stderr)
	var (
		includeDeprecated bool
		genFlags          openAPIGenerationFlags
		remote            openAPIRemoteFlags
	)

	genFlags.bind(
		fs,
		"Default output .http file path",
		"Default output directory for split-by-tag export",
	)
	fs.BoolVar(&includeDeprecated, "include-deprecated", false, "Include deprecated operations by default")
	remote.bind(fs)

	if done, err := parseOpenAPISubFlags(fs, args, stdout); done || err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return cli.UsageError(errors.New("openapi explore: expected at most one [path|url] argument"))
	}
	target := "."
	if fs.NArg() == 1 {
		target = strings.TrimSpace(fs.Arg(0))
	}
	if err := remote.checkSource(target); err != nil {
		return err
	}

	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return cli.UsageError(errors.New(
			"openapi explore requires an interactive terminal (use `resterm openapi list` or `resterm openapi import` non-interactively)",
		))
	}

	parseOpts, client, err := remote.buildParseConfig()
	if err != nil {
		return err
	}
	genOpts, err := genFlags.build()
	if err != nil {
		return err
	}

	ts, themeErr := loadThemeState()
	if themeErr != nil {
		log.Printf("%v", themeErr)
	}

	ex := openapiexplorer.New(openapiexplorer.Config{
		Theme:              ts.def.Theme,
		Loader:             openapi.NewSourceLoader(parser.Loader{Client: client}, target, parseOpts.Headers),
		HeaderComment:      openapi.DefaultHeaderComment(version),
		DefaultOutput:      genFlags.outFile,
		DefaultSplitDir:    genFlags.outDir,
		InitialSource:      target,
		InitialResolveRefs: parseOpts.ResolveExternalRefs,
		InitialOptions:     genOpts,
		IncludeDeprecated:  includeDeprecated,
	})
	defer ex.Stop()

	final, err := tea.NewProgram(standaloneExplorer{ex: ex}, tea.WithAltScreen(), tea.WithContext(ctx)).Run()
	if err != nil {
		return fmt.Errorf("openapi explore: %w", err)
	}
	if summary := final.(standaloneExplorer).exported; summary != nil {
		writeOpenAPISummary(stdout, stderr, summary)
	}
	return nil
}

type standaloneExplorer struct {
	ex       *openapiexplorer.Model
	exported *openapi.WriteSummary
}

func (s standaloneExplorer) Init() tea.Cmd { return s.ex.Init() }

func (s standaloneExplorer) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case openapiexplorer.CloseMsg:
		return s, tea.Quit
	case openapiexplorer.ExportedMsg:
		s.exported = msg.Summary
		return s, tea.Quit
	}
	return s, s.ex.Update(msg)
}

func (s standaloneExplorer) View() string { return s.ex.View() }
