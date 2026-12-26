package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"diffhub/internal/git"
)

// Styles.
var (
	titleStyle    = lipgloss.NewStyle().Foreground(colPrimary).Bold(true)
	versionStyle  = lipgloss.NewStyle().Foreground(colSecondary)
	secondaryText = lipgloss.NewStyle().Foreground(colSecondary)
	accentText    = lipgloss.NewStyle().Foreground(colAccent)
	branchText    = lipgloss.NewStyle().Foreground(colBranch)
	additionText  = lipgloss.NewStyle().Foreground(colAddition)
	deletionText  = lipgloss.NewStyle().Foreground(colDeletion)
	boxBorder     = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colBorder)
	focusStyle    = lipgloss.NewStyle().Background(colSelectedBG)
)

// View renders the whole screen.
func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.BackgroundColor = colBackground
	v.ForegroundColor = colPrimary
	return v
}

func (m Model) render() string {
	// 19 строк — минимальная высота полного экрана: хром интерфейса
	// (заголовок, панель итогов, подвал) плюс список из одной строки.
	if m.width < 50 || m.height < 19 {
		return truncate("DiffHub needs a larger terminal window (about 80x24 or more).", m.width)
	}

	var sections []string

	// Header.
	header := m.headerLine(titleStyle.Render("DiffHub"), versionStyle.Render(Version))
	sections = append(sections, header, "")

	// Repository list.
	sections = append(sections, m.renderListBox())

	// Summary.
	sections = append(sections, m.renderSummary())

	// Footer: shortcuts and status.
	sections = append(sections, "", m.shortcutsLine(), m.statusLine())

	base := strings.Join(sections, "\n")

	if m.mode != modeList {
		return m.overlayDialog(base)
	}
	return base
}

// Geometry helpers.

// listHeight is the height of the repository box, borders included.
func (m Model) listHeight() int {
	h := m.height - 13 // header + summary + footer chrome
	if h < 7 {
		h = 7
	}
	return h
}

// lineW is the usable width of one line inside a full-width box.
func (m Model) lineW() int { return m.width - 2 }

// contentW is the usable width for text between the box padding.
func (m Model) contentW() int { return m.width - 4 }

// visibleRows is how many repository rows fit in the list box.
func (m Model) visibleRows() int {
	rowsArea := m.listHeight() - 2 - 1 // borders + box header
	v := rowsArea / (rowLines + rowSpacing)
	if v < 1 {
		v = 1
	}
	return v
}

// hline joins a left and a right part on one line, padded to the full width.
func (m Model) hline(left, right string, width int) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

// headerLine pads the header to the terminal width.
func (m Model) headerLine(left, right string) string {
	return m.hline(" "+left, right+" ", m.width)
}

// renderListBox draws the bordered repository list.
func (m Model) renderListBox() string {
	w := m.lineW()

	// In-box header row.
	count := fmt.Sprintf("%d/%d selected ", m.selectedCount(), len(m.rows))
	head := m.hline(" REPOSITORIES", secondaryText.Render(count), w)

	var b strings.Builder
	b.WriteString(head)
	b.WriteString("\n\n")

	if len(m.rows) == 0 {
		empty := secondaryText.Render(truncate("No repositories registered. Press a to add one.", w-2))
		b.WriteString(m.hline(" "+empty, "", w))
		for i := 0; i < m.listHeight()-5; i++ {
			b.WriteString("\n")
		}
	} else {
		visible := m.visibleRows()
		for i := m.offset; i < len(m.rows) && i < m.offset+visible; i++ {
			if i > m.offset {
				b.WriteString("\n")
			}
			b.WriteString(m.renderRow(i))
		}
	}

	// Fill the box to its fixed height.
	for used := lipgloss.Height(b.String()); used < m.listHeight()-2; used++ {
		b.WriteString("\n")
	}

	return boxBorder.Render(b.String())
}

// renderRow draws one repository row: three lines plus focus background.
func (m Model) renderRow(i int) string {
	row := m.rows[i]
	focused := i == m.cursor
	w := m.contentW()

	name := baseName(row.Path)

	// Line 1: cursor, checkbox, name — and the +added -deleted stats.
	check := "[ ]"
	checkStyle := secondaryText
	if row.Selected {
		check = "[x]"
		checkStyle = additionText
	}
	cursor := "  "
	if focused {
		cursor = "❯ "
	}

	nameStyle := lipgloss.NewStyle().Foreground(colPrimary)
	if focused {
		nameStyle = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	}

	// Правая часть считается первой: бюджет имени зависит от её ширины,
	// чтобы строка никогда не превышала ширину терминала.
	var right1 string
	if row.Err != nil {
		right1 = deletionText.Render(truncate("error: "+row.Err.Error(), 40))
	} else if row.Info == nil {
		right1 = secondaryText.Render("loading…")
	} else {
		right1 = statsText(row.Info.Stats)
	}
	// 2 — курсор, 4 — чекбокс, 1 — пробел после чекбокса, 1 — зазор.
	nameBudget := w - lipgloss.Width(right1) - 8
	if nameBudget < 5 {
		nameBudget = 5
	}
	left1 := cursor + checkStyle.Render(check) + " " + nameStyle.Render(truncate(name, nameBudget))

	// Line 2: branch and file count.
	var left2, right2 string
	if row.Err != nil {
		// 2 — отступ слева, 1 — гарантированный зазор hline.
		left2 = "  " + deletionText.Render(truncate(row.Err.Error(), w-3))
	} else if row.Info == nil {
		left2 = "  " + secondaryText.Render("loading…")
	} else {
		branch := truncate(row.Info.Branch, w-14)
		left2 = "  " + branchText.Render(branch)
		files := fmt.Sprintf("%d file", row.Info.Stats.ChangedFiles)
		if row.Info.Stats.ChangedFiles != 1 {
			files += "s"
		}
		if row.Err == nil && row.Info != nil && row.Info.Stats.ChangedFiles == 0 {
			right2 = secondaryText.Render("clean")
		} else {
			right2 = secondaryText.Render(files)
		}
	}

	// Line 3: root path.
	pathStyle := secondaryText
	if focused {
		pathStyle = lipgloss.NewStyle().Foreground(colSecondary).Background(colSelectedBG)
	}
	left3 := "  " + pathStyle.Render(truncate(row.Path, w-3))

	lines := []string{
		m.hline(left1, right1, w),
		m.hline(left2, right2, w),
		m.hline(left3, "", w),
	}

	if focused {
		for j, line := range lines {
			lines[j] = focusStyle.Render(line)
		}
	}
	return strings.Join(lines, "\n")
}

// statsText renders "+A -D" in green and red.
func statsText(s git.Stats) string {
	return additionText.Render("+"+itoa(s.Additions)) + " " +
		deletionText.Render("-"+itoa(s.Deletions))
}

// renderSummary рисует панель итогов по выбранным репозиториям.
// Строки без загруженной статистики помечаются как неполные: это
// отличается от подтверждённого нуля изменений.
func (m Model) renderSummary() string {
	w := m.lineW()

	var files, additions, deletions int
	missing := 0
	for _, r := range m.rows {
		if !r.Selected {
			continue
		}
		if r.Info == nil {
			missing++
			continue
		}
		files += r.Info.Stats.ChangedFiles
		additions += r.Info.Stats.Additions
		deletions += r.Info.Stats.Deletions
	}

	head := accentText.Render(" SUMMARY")
	// На узких терминалах промежутки сокращаются, чтобы строка
	// заголовков не превышала ширину окна.
	labelPad := 8
	if w < 54 {
		labelPad = 4
	}
	values := secondaryText.Render(" Repositories") + strings.Repeat(" ", labelPad) +
		secondaryText.Render("Changed files") + strings.Repeat(" ", labelPad) +
		secondaryText.Render("Changes ")
	// На узких терминалах промежутки сокращаются, чтобы строки
	// итогов не превышали ширину окна даже с большими числами.
	countPad := 14
	if w < 60 {
		countPad = 6
	}
	if w < 54 {
		countPad = 4
	}
	counts := accentText.Render(fmt.Sprintf("      %d", m.selectedCount())) + strings.Repeat(" ", countPad) +
		fmt.Sprintf("%d", files) + strings.Repeat(" ", countPad) +
		statsText(git.Stats{Additions: additions, Deletions: deletions})
	caption := secondaryText.Render(" HEAD · Staged + Unstaged + Untracked")
	if missing > 0 {
		hint := secondaryText.Render(fmt.Sprintf("%d not loaded ", missing))
		// Подсказка показывается только когда помещается в строку.
		if lipgloss.Width(caption)+lipgloss.Width(hint)+2 <= w {
			caption = m.hline(caption, hint, w)
		}
	}

	lines := []string{
		m.hline(head, "", w),
		m.hline(values, "", w),
		m.hline(counts, "", w),
		"",
		m.hline(caption, "", w),
	}
	return boxBorder.Render(strings.Join(lines, "\n"))
}

// shortcutsLine renders the footer key hints for the current mode.
func (m Model) shortcutsLine() string {
	var text string
	switch m.mode {
	case modeAdd:
		text = "Enter Confirm   Esc Cancel"
	case modeConfirmRemove:
		text = "Enter Remove   Esc Cancel"
	case modeConfirmCopy:
		text = "Enter Copy anyway   Esc Cancel"
	default:
		text = "↑↓ Navigate   Space Select   a Add   d Remove   r Refresh   c Copy   q Quit"
	}
	return m.hline(" "+secondaryText.Render(truncate(text, m.width-4)), "", m.width)
}

// statusLine рисует однострочное сообщение о состоянии.
// Текст обрезается с удалением escape-кодов, чтобы сторонние данные
// не ломали ширину и не управляли терминалом.
func (m Model) statusLine() string {
	text := m.statusText
	var style lipgloss.Style
	switch m.statusKind {
	case statusSuccess:
		style = additionText
	case statusError:
		style = deletionText
	default:
		style = secondaryText
	}
	if m.mode == modeList {
		switch m.copying {
		case copyCollecting:
			text = "Collecting changes…"
		case copyWriting:
			text = "Copying to clipboard…"
		}
	}
	return m.hline(" "+style.Render(truncate(text, m.width-4)), "", m.width)
}

// overlayDialog centers a dialog box on top of the rendered base screen.
func (m Model) overlayDialog(base string) string {
	dialog := m.renderDialog()

	dw := lipgloss.Width(dialog)
	dh := lipgloss.Height(dialog)
	x := (m.width - dw) / 2
	y := (m.height - dh) / 2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}

	baseLayer := lipgloss.NewLayer(base)
	dialogLayer := lipgloss.NewLayer(dialog).X(x).Y(y).Z(10)
	return lipgloss.NewCompositor(baseLayer, dialogLayer).Render()
}

// renderDialog draws the content of the active dialog box.
func (m Model) renderDialog() string {
	maxW := 60
	if m.contentW() < maxW {
		maxW = m.contentW()
	}

	var lines []string
	switch m.mode {
	case modeAdd:
		lines = append(lines,
			accentText.Render(" ADD REPOSITORY"),
			"",
			" "+m.input.View(),
			"",
			secondaryText.Render(" Enter Confirm · Esc Cancel"))
	case modeConfirmRemove:
		name := "?"
		if m.removeIndex >= 0 && m.removeIndex < len(m.rows) {
			// Имя репозитория — внешний текст: очищаем и подгоняем
			// по ширине, чтобы диалог не ломал разметку.
			name = truncate(baseName(m.rows[m.removeIndex].Path), maxW-22)
		}
		lines = append(lines,
			deletionText.Render(" REMOVE REPOSITORY"),
			"",
			fmt.Sprintf(" Remove %s from DiffHub?", name),
			secondaryText.Render(" Files on disk are not touched."),
			"",
			secondaryText.Render(" Enter Remove · Esc Cancel"))
	case modeConfirmCopy:
		lines = append(lines,
			deletionText.Render(" SENSITIVE FILES IN DIFF"),
			"",
			" The diff contains files that often hold secrets:")
		show := m.pending.files
		if len(show) > 5 {
			show = show[:5]
		}
		for _, f := range show {
			lines = append(lines, deletionText.Render("   "+truncate(f, maxW-6)))
		}
		if rest := len(m.pending.files) - 5; rest > 0 {
			lines = append(lines, secondaryText.Render(fmt.Sprintf("   …and %d more", rest)))
		}
		lines = append(lines,
			"",
			" Copy anyway?",
			secondaryText.Render(" Enter Copy · Esc Cancel"))
	default:
		return ""
	}

	width := maxW + 2
	for i, line := range lines {
		lines[i] = padRight(line, width)
	}
	return boxBorder.Render(strings.Join(lines, "\n"))
}

// Helpers.

// baseName returns the repository display name: the final path element.
func baseName(path string) string {
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		return path
	}
	name := filepath.Base(trimmed)
	if name == "." || name == "/" {
		return path
	}
	return name
}

// truncate подгоняет внешний текст под ширину max видимых ячеек,
// помечая обрезание знаком "…". Управляющие последовательности и
// управляющие символы удаляются: сторонний текст (имена, пути, ошибки
// Git) не должен управлять терминалом или ломать ширину.
func truncate(s string, max int) string {
	if max < 2 {
		max = 2
	}
	clean := sanitizeDisplay(s)
	if ansi.StringWidth(clean) <= max {
		return clean
	}
	return ansi.Truncate(clean, max-1, "…")
}

// sanitizeDisplay удаляет escape-последовательности и управляющие
// символы из текста перед выводом в терминал. Сам путь или патч
// при этом не меняются — очистка касается только отображения.
func sanitizeDisplay(s string) string {
	clean := ansi.Strip(s)
	var b strings.Builder
	for _, r := range clean {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// padRight pads a line with spaces up to width cells.
func padRight(s string, width int) string {
	gap := width - lipgloss.Width(s)
	if gap < 0 {
		gap = 0
	}
	return s + strings.Repeat(" ", gap)
}

// itoa is a tiny fmt.Sprintf replacement for hot row rendering.
func itoa(n int) string { return fmt.Sprintf("%d", n) }
