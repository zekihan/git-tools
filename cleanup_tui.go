package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"
)

var errTooManyCleanupArgs = errors.New("too many arguments for cleanup command")

type cleanupLoaded struct {
	err        error
	notice     string
	dir        string
	entries    []cleanupEntry
	generation int
}
type cleanupPreviewMsg struct {
	entry      cleanupEntry
	text       string
	generation int
}
type cleanupRiskMsg struct {
	err     error
	byEntry map[cleanupEntry][]string
	risks   []string
}

//nolint:containedctx // Bubble Tea commands need the command lifetime context.
type cleanupModel struct {
	ctx             context.Context
	loadErr         error
	selected        map[cleanupEntry]bool
	reviewedRisks   map[cleanupEntry][]string
	pendingBatch    []cleanupEntry
	pending         cleanupEntry
	preview         string
	dir             string
	notice          string
	risks           []string
	entries         []cleanupEntry
	height          int
	offset          int
	generation      int
	width           int
	cursor          int
	loading         bool
	busy            bool
	confirm         bool
	forceConfirm    bool
	both            bool
	lightBackground bool
	colorless       bool
	noColor         bool
}

func handleCleanupCmd(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cleanup", flag.ContinueOnError)

	flags.Usage = printCleanupHelp

	err := flags.Parse(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}

		return fmt.Errorf("parse cleanup options: %w", err)
	}

	if flags.NArg() > 1 {
		return fmt.Errorf("%w: expected at most one directory", errTooManyCleanupArgs)
	}

	dir := "."
	if flags.NArg() == 1 {
		dir = os.ExpandEnv(flags.Arg(0))
	}

	dir, err = filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve cleanup directory: %w", err)
	}

	if flags.NArg() == 0 {
		dir, err = cleanupDefaultDir(ctx, dir)
		if err != nil {
			return err
		}
	}

	profile, noColor := tuiColorProfile(
		colorprofile.Detect(os.Stdout, os.Environ()),
		os.Getenv("NO_COLOR"), os.Getenv("CLICOLOR"), os.Getenv("CLICOLOR_FORCE"),
	)

	model := cleanupModel{
		ctx:             ctx,
		dir:             dir,
		width:           tuiInitialWidth,
		height:          tuiInitialHeight,
		loading:         true,
		lightBackground: tuiLightBackground(os.Getenv("COLORFGBG")),
		colorless:       profile <= colorprofile.ASCII,
		noColor:         noColor,
	}

	final, err := tea.NewProgram(model, tea.WithContext(ctx), tea.WithColorProfile(profile)).Run()
	if err != nil {
		return fmt.Errorf("run cleanup: %w", err)
	}

	if result, ok := final.(cleanupModel); ok {
		return result.loadErr
	}

	return nil
}

//nolint:gocritic // Value models keep asynchronous command snapshots independent.
func (model cleanupModel) Init() tea.Cmd {
	return tea.Batch(model.load(""), tea.RequestBackgroundColor)
}

//nolint:ireturn,gocyclo,gocognit,gocritic // Bubble Tea events form one state machine with immutable snapshots.
func (model cleanupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.ColorProfileMsg:
		model.colorless = model.noColor || msg.Profile <= colorprofile.ASCII
	case tea.BackgroundColorMsg:
		model.lightBackground = !msg.IsDark()
	case tea.WindowSizeMsg:
		model.width, model.height = msg.Width, msg.Height
	case cleanupLoaded:
		return model.loaded(msg)
	case cleanupPreviewMsg:
		if msg.generation == model.generation && len(model.entries) > 0 &&
			model.entries[model.cursor] == msg.entry {
			model.preview = msg.text
		}
	case cleanupRiskMsg:
		model.busy = false
		if msg.err != nil {
			model.notice = msg.err.Error()

			return model, nil
		}

		if len(msg.risks) > 0 {
			model.reviewedRisks = msg.byEntry
			model.risks, model.forceConfirm, model.offset = msg.risks, true, 0

			return model, nil
		}

		return model.startDelete(nil)
	case tea.PasteMsg:
		return model.paste(msg.Content), nil
	case tea.KeyPressMsg:
		key := msg.String()
		if key == "ctrl+c" {
			return model, tea.Quit
		}

		if model.busy {
			return model, nil
		}

		if cleanupNeedsResize(&model) {
			if key == "q" || key == "esc" {
				return model, tea.Quit
			}

			return model, nil
		}

		if (model.confirm || model.forceConfirm) &&
			(msg.Code == tea.KeyPgDown || msg.Code == tea.KeyPgUp) {
			step := tuiScrollStep
			if msg.Code == tea.KeyPgUp {
				step = -step
			}

			model.offset = max(0, model.offset+step)

			return model, nil
		}

		if model.forceConfirm {
			return model.forceKey(msg)
		}

		if model.confirm {
			model.confirm = false
			if key == "y" {
				model.busy = true

				return model, model.checkRisks()
			}

			return model, nil
		}

		switch key {
		case "q", "esc":
			return model, tea.Quit
		case "r":
			model.loading = true
			model.generation++

			return model, model.load("")
		case "up", "k":
			model.cursor = max(0, model.cursor-1)
			model.offset = 0
			model.preview = "Loading preview..."

			return model, model.previewCmd()
		case "down", "j":
			model.cursor = max(0, min(len(model.entries)-1, model.cursor+1))
			model.offset = 0
			model.preview = "Loading preview..."

			return model, model.previewCmd()
		case "pgup", tuiPageDownKey:
			rows := tuiBodyRows(model.height-tuiChromeHeight, cleanupDiffReservedRows)
			lineCount := strings.Count(model.preview, "\n") + 1
			model.offset = tuiScrollPage(model.offset, lineCount, rows, key == tuiPageDownKey)
		case "space", " ":
			if len(model.entries) > 0 && !model.loading {
				model = model.toggleSelection(false)
			}
		case "a":
			if !model.loading && len(model.entries) > 0 {
				model = model.toggleSelection(true)
			}
		case "d", "b":
			if len(model.entries) > 0 && !model.loading {
				model.pendingBatch = model.cleanupSelection()
				if len(model.pendingBatch) == 0 {
					model.notice = model.entries[model.cursor].blocked

					return model, nil
				}

				model.pending = model.pendingBatch[0]
				model.both, model.confirm, model.offset = key == "b", true, 0
			}
		}
	}

	return model, nil
}

//nolint:gocritic // Bubble Tea keeps immutable value model snapshots.
func (model cleanupModel) View() tea.View {
	content := renderCleanup(&model)
	if model.colorless {
		// Lip Gloss v1 omitted all styling, including bold, for colorless output.
		content = ansi.Strip(content)
	}

	view := tea.NewView(content)
	view.AltScreen = true

	return view
}

//nolint:gocritic // Value models keep asynchronous command snapshots independent.
func (model cleanupModel) load(notice string) tea.Cmd {
	return func() tea.Msg {
		entries, err := loadCleanupEntries(model.ctx, model.dir)

		return cleanupLoaded{
			entries:    entries,
			err:        err,
			notice:     notice,
			generation: model.generation,
		}
	}
}

//nolint:gocritic // Value models keep asynchronous command snapshots independent.
func (model cleanupModel) previewCmd() tea.Cmd {
	if len(model.entries) == 0 {
		return nil
	}

	entry := model.entries[model.cursor]

	return func() tea.Msg {
		return cleanupPreviewMsg{
			entry:      entry,
			text:       cleanupPreview(model.ctx, entry),
			generation: model.generation,
		}
	}
}

//nolint:ireturn,gocritic // Bubble Tea uses immutable value model snapshots.
func (model cleanupModel) forceKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	reviewedRisks := model.reviewedRisks

	model.forceConfirm, model.reviewedRisks = false, nil
	if key.String() == "y" {
		return model.startDelete(reviewedRisks)
	}

	return model, nil
}

//nolint:gocritic // Value models keep input updates independent.
func (model cleanupModel) paste(_ string) cleanupModel {
	if !model.busy {
		model.confirm, model.forceConfirm, model.reviewedRisks = false, false, nil
	}

	return model
}

//nolint:ireturn,gocritic // Bubble Tea uses immutable value model snapshots.
func (model cleanupModel) startDelete(
	approvedRisks map[cleanupEntry][]string,
) (tea.Model, tea.Cmd) {
	model.busy = true
	model.generation++
	batch, both := model.pendingEntries(), model.both

	return model, func() tea.Msg {
		notice := cleanupDeleteBatch(model.ctx, batch, both, approvedRisks)

		dir := model.dir

		_, statErr := os.Stat(dir)
		if os.IsNotExist(statErr) {
			dir = batch[0].repo
		}

		entries, loadErr := loadCleanupEntries(model.ctx, dir)

		return cleanupLoaded{
			entries:    entries,
			err:        loadErr,
			notice:     notice,
			dir:        dir,
			generation: model.generation,
		}
	}
}

//nolint:gocritic // Value models keep asynchronous command snapshots independent.
func (model cleanupModel) action() string {
	if len(model.pendingBatch) > 1 {
		actions := make([]string, 0, len(model.pendingBatch))

		for _, entry := range model.pendingBatch {
			actions = append(actions, entry.repo+" / "+entry.action(model.both))
		}

		return fmt.Sprintf("%d selected items:\n%s", len(actions), strings.Join(actions, "\n"))
	}

	action := model.pending.action(model.both)
	if model.pending.scope != "" && model.pending.path == "" {
		return model.pending.repo + " / " + action
	}

	return action
}

func (entry *cleanupEntry) action(both bool) string {
	if entry.path == "" {
		return "delete branch " + entry.branch
	}

	if entry.branch == "" {
		return "remove worktree " + entry.path + " (detached HEAD)"
	}

	if both {
		return "remove worktree " + entry.path + " and delete branch " + entry.branch
	}

	return "remove worktree " + entry.path + " (keep branch)"
}

//nolint:ireturn,gocritic // Load results update an immutable Bubble Tea model.
func (model cleanupModel) loaded(msg cleanupLoaded) (tea.Model, tea.Cmd) {
	if msg.generation != model.generation {
		return model, nil
	}

	model.confirm, model.forceConfirm, model.reviewedRisks = false, false, nil
	model.loading, model.busy = false, false
	model.selected, model.pendingBatch = nil, nil
	model.loadErr = msg.err

	model.notice = msg.notice
	if msg.dir != "" {
		model.dir = msg.dir
	}

	if msg.err != nil {
		model.entries = nil
		model.cursor, model.offset, model.preview = 0, 0, ""

		if msg.notice == "" {
			model.notice = msg.err.Error()
		} else {
			model.notice = fmt.Sprintf("%s Reload failed: %v", msg.notice, msg.err)
		}

		return model, nil
	}

	model.entries = msg.entries
	model.cursor = max(0, min(model.cursor, len(model.entries)-1))
	model.offset, model.preview = 0, "Loading preview..."

	return model, model.previewCmd()
}
