package cmd

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"gdrive-fast-backup/core"
)

// ── Styles ───────────────────────────────────────────────────────────────────

var (
	styleHeader  = lipgloss.NewStyle().Bold(true)
	styleDivider = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	styleDone    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))   // green
	styleError   = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))   // red
	styleSkip    = lipgloss.NewStyle().Foreground(lipgloss.Color("240")) // grey
	styleActive  = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))   // blue
)

// ── Messages ─────────────────────────────────────────────────────────────────

type progressMsg core.FileProgress
type tickMsg time.Time
type downloadDoneMsg struct{}

// ── Model ────────────────────────────────────────────────────────────────────

type workerRow struct {
	workerID int
	name     string
	size     int64
	bytes    int64
	speed    float64
	status   core.DownloadStatus
}

type progressModel struct {
	rows        []*workerRow
	rowByWorker map[int]*workerRow
	totalSize   int64
	doneBytes   int64
	startTime   time.Time
	progCh      <-chan core.FileProgress
}

func newProgressModel(progCh <-chan core.FileProgress, totalSize int64) progressModel {
	return progressModel{
		rowByWorker: make(map[int]*workerRow),
		totalSize:   totalSize,
		startTime:   time.Now(),
		progCh:      progCh,
	}
}

func (m progressModel) Init() tea.Cmd {
	return tea.Batch(listenProgress(m.progCh), tick())
}

func (m progressModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case progressMsg:
		p := core.FileProgress(msg)
		m.applyProgress(p)
		return m, listenProgress(m.progCh)

	case downloadDoneMsg:
		return m, tea.Quit

	case tickMsg:
		return m, tick()

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *progressModel) applyProgress(p core.FileProgress) {
	row, exists := m.rowByWorker[p.WorkerID]
	if !exists {
		row = &workerRow{workerID: p.WorkerID}
		m.rows = append(m.rows, row)
		m.rowByWorker[p.WorkerID] = row
	}
	row.workerID = p.WorkerID
	row.name = filepath.Base(p.FilePath)
	row.size = p.Total
	row.bytes = p.Bytes
	row.speed = p.Speed
	row.status = p.Status

	if p.Status == core.StatusCompleted {
		m.doneBytes += p.Total
	}
}

func (m progressModel) View() string {
	var b strings.Builder

	// ── Overall progress bar ──────────────────────────────────────────────────
	elapsed := time.Since(m.startTime).Seconds()
	var overallPct float64
	if m.totalSize > 0 {
		overallPct = float64(m.doneBytes) / float64(m.totalSize)
		if overallPct > 1 {
			overallPct = 1
		}
	}

	var speed float64
	if elapsed > 0 {
		speed = float64(m.doneBytes) / elapsed
	}

	var eta string
	if speed > 0 && m.totalSize > m.doneBytes {
		secs := float64(m.totalSize-m.doneBytes) / speed
		eta = fmt.Sprintf("ETA %ds", int(secs))
	} else {
		eta = "ETA —"
	}

	bar := renderBar(overallPct, 20)
	overallLine := fmt.Sprintf("Overall  %s  %3.0f%%  |  %s / %s  |  %s  |  %s",
		bar,
		overallPct*100,
		formatBytes(m.doneBytes),
		formatBytes(m.totalSize),
		formatSpeed(speed),
		eta,
	)
	b.WriteString(styleHeader.Render(overallLine))
	b.WriteString("\n\n")

	// ── Worker table ─────────────────────────────────────────────────────────
	header := fmt.Sprintf("%-6s  %-40s  %-8s  %-10s  %s",
		"Worker", "File", "Size", "Speed", "Status")
	b.WriteString(styleHeader.Render(header))
	b.WriteString("\n")
	b.WriteString(styleDivider.Render(strings.Repeat("─", 80)))
	b.WriteString("\n")

	for _, row := range m.rows {
		b.WriteString(renderRow(row))
		b.WriteString("\n")
	}

	return b.String()
}

func renderRow(row *workerRow) string {
	worker := fmt.Sprintf("W%d", row.workerID)
	name := row.name
	if len(name) > 40 {
		name = "…" + name[len(name)-39:]
	}

	size := "—"
	if row.size > 0 {
		size = formatBytes(row.size)
	}

	spd := "—"
	if row.speed > 0 {
		spd = formatSpeed(row.speed)
	}

	var statusStr string
	switch row.status {
	case core.StatusDownloading:
		pct := 0.0
		if row.size > 0 {
			pct = float64(row.bytes) / float64(row.size) * 100
		}
		statusStr = styleActive.Render(fmt.Sprintf("downloading %.0f%%", pct))
	case core.StatusExporting:
		statusStr = styleActive.Render("exporting")
	case core.StatusCompleted:
		statusStr = styleDone.Render("done")
	case core.StatusSkipped:
		statusStr = styleSkip.Render("skipped")
	case core.StatusError:
		statusStr = styleError.Render("error")
	}

	line := fmt.Sprintf("%-6s  %-40s  %-8s  %-10s  %s",
		worker, name, size, spd, statusStr)
	return line
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func renderBar(pct float64, width int) string {
	filled := int(pct * float64(width))
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func formatBytes(b int64) string {
	if b <= 0 {
		return "0 B"
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGT"[exp])
}

func formatSpeed(bps float64) string {
	if bps <= 0 {
		return "—"
	}
	return formatBytes(int64(bps)) + "/s"
}

// ── tea.Cmd helpers ───────────────────────────────────────────────────────────

func listenProgress(ch <-chan core.FileProgress) tea.Cmd {
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return downloadDoneMsg{}
		}
		return progressMsg(p)
	}
}

func tick() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}
