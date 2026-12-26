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
	partialText   = lipgloss.NewStyle().Foreground(colPartial)
	boxBorder     = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colBorder)
	focusStyle    = lipgloss.NewStyle().Background(colSelectedBG)
	statusBarBG   = lipgloss.NewStyle().Background(colStatusBG)
)

// View renders the whole screen.
func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.BackgroundColor = colBackground
	v.ForegroundColor = colPrimary
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m Model) render() string {
	// 19 строк — минимальная высота полного экрана.
	if m.width < 50 || m.height < 19 {
		return truncate("DiffHub needs a larger terminal window (about 80x24 or more).", m.width)
	}

	sections := []string{
		m.headerLine(titleStyle.Render("DiffHub"), versionStyle.Render(Version)),
	}
	if m.searchActive() {
		sections = append(sections, m.renderSearchBar())
	}
	sections = append(sections,
		m.renderListBox(),
		m.renderFocusBar(),
		m.renderSummary(),
		m.statusLine(),
		m.shortcutsLine(),
	)

	base := strings.Join(sections, "\n")

	if m.mode != modeList && m.mode != modeSearch {
		return m.overlayDialog(base)
	}
	return base
}

func (m Model) searchActive() bool {
	return m.mode == modeSearch || m.searchQuery != ""
}

// Geometry helpers.

// listHeight — полная высота рамки списка (включая границы).
func (m Model) listHeight() int {
	// Хром: header(1) + focus(1) + summary(4) + status(1) + shortcuts(1) = 8.
	chrome := 8
	if m.searchActive() {
		chrome++
	}
	h := m.height - chrome
	if h < 5 {
		h = 5
	}
	return h
}

// listAreaHeight — число строк для элементов списка внутри рамки.
func (m Model) listAreaHeight() int {
	area := m.listHeight() - 3 // top border + box header + bottom border
	if area < 2 {
		return 2
	}
	return area
}

// lineW is the usable width of one line inside a full-width box.
func (m Model) lineW() int { return m.width - 2 }

// contentW is the usable width for text between the box padding.
func (m Model) contentW() int { return m.width - 4 }

// hlineBG соединяет левую и правую части строки, заполняя всю ширину width
// единым фоном (включая пробельный зазор между частями), чтобы ANSI-сбросы
// внутренних стилей не оставляли «дыр» в подсветке строки под курсором.
func (m Model) hlineBG(left, right string, width int, bg lipgloss.Style) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + bg.Render(strings.Repeat(" ", gap)) + right
}

// withBG возвращает копию стиля с применённым фоном, если он задан.
func withBG(base lipgloss.Style, hasBG bool, bgColor lipgloss.Style) lipgloss.Style {
	if !hasBG {
		return base
	}
	return base.Background(bgColor.GetBackground())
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

// renderSearchBar рисует строку поиска / фильтра.
func (m Model) renderSearchBar() string {
	hidden := m.hiddenSelectedCount()
	var right string
	if hidden > 0 {
		label := fmt.Sprintf("%d selected hidden by filter ", hidden)
		if m.width < 68 {
			label = fmt.Sprintf("%d hidden ", hidden)
		}
		right = partialText.Render(label)
	} else if m.mode == modeSearch {
		right = secondaryText.Render("Enter Apply · Esc Clear ")
	} else {
		right = secondaryText.Render("/ Edit · Esc Clear ")
	}

	rightW := lipgloss.Width(right)
	maxLeft := m.width - rightW - 2
	if maxLeft < 10 {
		maxLeft = 10
	}

	var left string
	if m.mode == modeSearch {
		inp := m.searchInput
		// Prompt ("/ ") + cursor cell + left space occupy ~4 cells.
		inpW := maxLeft - 4
		if inpW < 6 {
			inpW = 6
		}
		inp.SetWidth(inpW)
		left = " " + inp.View()
		if lw := lipgloss.Width(left); lw > maxLeft {
			left = ansi.Truncate(left, maxLeft, "")
		}
	} else {
		left = " " + accentText.Render("/ ") + truncate(m.searchQuery, maxLeft-3)
	}
	return statusBarBG.Render(m.hline(left, right, m.width))
}

// renderListBox рисует рамку списка с полосой прокрутки и диапазоном элементов.
func (m Model) renderListBox() string {
	w := m.lineW()
	areaH := m.listAreaHeight()
	totalItems := len(m.items)
	visCount := m.visibleItemCount(m.offset)

	// Однозначные счётчики: количество репозиториев отдельно от элементов дерева.
	counts := fmt.Sprintf("Selected: %d · Total: %d %s", m.selectedCount(), len(m.repos), pluralWord(len(m.repos), "repo", "repos"))
	if totalItems > 0 {
		first := m.offset + 1
		last := m.offset + visCount
		if last > totalItems {
			last = totalItems
		}
		counts += fmt.Sprintf(" · Items: %d-%d/%d", first, last, totalItems)
	}
	head := m.hline(" REPOSITORIES", secondaryText.Render(truncate(counts, w-16))+" ", w)

	var lines []string
	if totalItems == 0 {
		var msg string
		if m.searchQuery != "" {
			msg = "No repositories match the filter. Press Esc to clear."
		} else {
			msg = "No repositories registered. Press a to add one."
		}
		lines = append(lines, m.hline(" "+secondaryText.Render(truncate(msg, w-2)), "", w))
	} else {
		// Нужна ли полоса прокрутки: проверяем, помещаются ли все элементы.
		showScrollbar := totalItems > visCount || m.offset > 0
		rowW := w - 2
		if showScrollbar {
			rowW = w - 3 // 1 колонка под scrollbar
		}
		if rowW < 10 {
			rowW = 10
		}

		var contentLines []string
		for i := m.offset; i < totalItems && i < m.offset+visCount; i++ {
			item := m.items[i]
			focused := i == m.cursor
			if item.kind == itemGroup {
				contentLines = append(contentLines, m.renderGroupLine(item.groupID, focused, rowW))
			} else {
				isLast := m.isLastRepoInGroup(i)
				contentLines = append(contentLines, m.renderRepoLines(item.repoID, focused, isLast, rowW)...)
			}
		}
		if len(contentLines) > areaH {
			contentLines = contentLines[:areaH]
		}
		for len(contentLines) < areaH {
			contentLines = append(contentLines, strings.Repeat(" ", rowW))
		}

		if showScrollbar {
			thumbStart, thumbLen := scrollbarGeometry(areaH, m.offset, visCount, totalItems)
			for idx, cl := range contentLines {
				bar := lipgloss.NewStyle().Foreground(colBorder).Render("│")
				if idx >= thumbStart && idx < thumbStart+thumbLen {
					bar = lipgloss.NewStyle().Foreground(colAccent).Render("┃")
				}
				lines = append(lines, " "+padRight(cl, rowW)+" "+bar)
			}
		} else {
			for _, cl := range contentLines {
				lines = append(lines, " "+padRight(cl, rowW)+" ")
			}
		}
	}

	for len(lines) < areaH {
		lines = append(lines, strings.Repeat(" ", w))
	}

	content := head + "\n" + strings.Join(lines[:areaH], "\n")
	return boxBorder.Render(content)
}

// scrollbarGeometry вычисляет положение и высоту бегунка полосы прокрутки.
func scrollbarGeometry(trackH, offset, visible, total int) (start, length int) {
	if total <= 0 || trackH <= 0 {
		return 0, 0
	}
	length = (trackH * visible) / total
	if length < 1 {
		length = 1
	}
	if length > trackH {
		length = trackH
	}
	maxOffset := total - visible
	if maxOffset <= 0 {
		return 0, trackH
	}
	maxStart := trackH - length
	start = (offset * maxStart) / maxOffset
	if start < 0 {
		start = 0
	}
	if start > maxStart {
		start = maxStart
	}
	return start, length
}

// renderGroupLine рисует визуально выделенный заголовок группы на всю
// ширину строки с единым фоном без разрывов между стилизованными частями.
func (m Model) renderGroupLine(groupID string, focused bool, w int) string {
	rowBG := statusBarBG
	if focused {
		rowBG = focusStyle
	}

	arrow := "▾"
	if m.searchQuery == "" && m.collapsed[groupID] {
		arrow = "▸"
	}
	cursor := "  "
	if focused {
		cursor = "❯ "
	}

	selected, total := m.groupCounts(groupID)
	var check string
	var checkStyle lipgloss.Style
	switch m.groupSelectionState(groupID) {
	case groupSelAll:
		check = "[x]"
		checkStyle = additionText
	case groupSelPartial:
		check = "[-]"
		checkStyle = partialText
	default:
		check = "[ ]"
		checkStyle = secondaryText
	}

	rightText := fmt.Sprintf("%d/%d %s", selected, total, pluralWord(total, "repo", "repos"))
	if m.searchQuery != "" {
		matches := m.groupVisibleMatches(groupID)
		rightText = fmt.Sprintf("%d %s · %d/%d total", matches, pluralWord(matches, "match", "matches"), selected, total)
	}
	right := withBG(secondaryText, true, rowBG).Render(rightText + " ")

	name := m.groupDisplayName(groupID)
	nameStyle := lipgloss.NewStyle().Foreground(colPrimary).Bold(true)
	if focused {
		nameStyle = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	} else if groupID == ungroupedID {
		nameStyle = lipgloss.NewStyle().Foreground(colSecondary).Bold(true)
	}

	// 2 cursor + 2 arrow + 4 check + 1 space + 1 trailing pad = 10
	nameBudget := w - lipgloss.Width(right) - 10
	if nameBudget < 5 {
		nameBudget = 5
	}
	arrowStyle := accentText
	if groupID == ungroupedID && !focused {
		arrowStyle = secondaryText
	}
	left := withBG(accentText, true, rowBG).Render(cursor) +
		withBG(arrowStyle, true, rowBG).Render(arrow+" ") +
		withBG(checkStyle, true, rowBG).Render(check) +
		rowBG.Render(" ") +
		withBG(nameStyle, true, rowBG).Render(truncate(name, nameBudget))
	return m.hlineBG(left, right, w, rowBG)
}

// renderRepoLines рисует компактную двухстрочную запись репозитория с
// отступами и направляющими дерева (├─, └─, │). Фон фокуса растягивается
// на всю ширину обеих строк, включая правую статистику.
func (m Model) renderRepoLines(repoID string, focused, isLast bool, w int) []string {
	repo, idx := m.repoByID(repoID)
	if idx < 0 {
		return []string{strings.Repeat(" ", w), strings.Repeat(" ", w)}
	}
	name := baseName(repo.Path)

	hasBG := focused
	rowBG := focusStyle
	plain := lipgloss.NewStyle()

	cursor := "  "
	if focused {
		cursor = "❯ "
	}

	guide1 := ""
	guide2 := ""
	if len(m.groups) > 0 {
		if isLast {
			guide1 = "  └─ "
			guide2 = "     "
		} else {
			guide1 = "  ├─ "
			guide2 = "  │  "
		}
	}

	check := "[ ]"
	checkStyle := secondaryText
	if repo.Selected {
		check = "[x]"
		checkStyle = additionText
	}

	nameStyle := lipgloss.NewStyle().Foreground(colPrimary)
	if focused {
		nameStyle = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	}

	var right1 string
	if repo.Err != nil {
		right1 = withBG(deletionText, hasBG, rowBG).Render("error ")
	} else if repo.Info == nil {
		right1 = withBG(secondaryText, hasBG, rowBG).Render("loading… ")
	} else {
		right1 = statsTextRow(repo.Info.Stats, hasBG, rowBG) + withBG(plain, hasBG, rowBG).Render(" ")
	}

	prefixW := lipgloss.Width(cursor) + lipgloss.Width(guide1) + 4 // "[x] "
	nameBudget := w - lipgloss.Width(right1) - prefixW - 1
	if nameBudget < 5 {
		nameBudget = 5
	}
	left1 := withBG(accentText, hasBG, rowBG).Render(cursor) +
		withBG(lipgloss.NewStyle().Foreground(colBorder), hasBG, rowBG).Render(guide1) +
		withBG(checkStyle, hasBG, rowBG).Render(check) +
		withBG(plain, hasBG, rowBG).Render(" ") +
		withBG(nameStyle, hasBG, rowBG).Render(truncate(name, nameBudget))

	// Строка 2: направляющая дерева, ветка и число изменённых файлов (или ошибка).
	metaGap := "    " // выравнивание ровно под именем репозитория (после "[x] ")
	lead2 := withBG(plain, hasBG, rowBG).Render("  ") +
		withBG(lipgloss.NewStyle().Foreground(colBorder), hasBG, rowBG).Render(guide2) +
		withBG(plain, hasBG, rowBG).Render(metaGap)

	var left2, right2 string
	if repo.Err != nil {
		left2 = lead2 + withBG(deletionText, hasBG, rowBG).Render(truncate(repo.Err.Error(), w-prefixW-1))
	} else if repo.Info == nil {
		left2 = lead2 + withBG(secondaryText, hasBG, rowBG).Render("loading…")
	} else {
		branch := truncate(repo.Info.Branch, w-prefixW-14)
		left2 = lead2 + withBG(branchText, hasBG, rowBG).Render(branch)
		if repo.Info.Stats.ChangedFiles == 0 {
			right2 = withBG(secondaryText, hasBG, rowBG).Render("clean ")
		} else {
			files := fmt.Sprintf("%d %s ", repo.Info.Stats.ChangedFiles, pluralWord(repo.Info.Stats.ChangedFiles, "file", "files"))
			right2 = withBG(secondaryText, hasBG, rowBG).Render(files)
		}
	}

	if hasBG {
		return []string{
			m.hlineBG(left1, right1, w, rowBG),
			m.hlineBG(left2, right2, w, rowBG),
		}
	}
	return []string{
		m.hline(left1, right1, w),
		m.hline(left2, right2, w),
	}
}

// statsTextRow форматирует "+A -D" с сохранением заданного фона строки.
func statsTextRow(s git.Stats, hasBG bool, rowBG lipgloss.Style) string {
	return withBG(additionText, hasBG, rowBG).Render("+"+itoa(s.Additions)) +
		withBG(lipgloss.NewStyle(), hasBG, rowBG).Render(" ") +
		withBG(deletionText, hasBG, rowBG).Render("-"+itoa(s.Deletions))
}

// renderFocusBar показывает полный путь сфокусированного репозитория
// или подсказку о масштабе выбора для сфокусированной группы.
func (m Model) renderFocusBar() string {
	item, ok := m.currentItem()
	if !ok {
		return m.hline(" "+secondaryText.Render("Path: —"), "", m.width)
	}
	if item.kind == itemGroup {
		_, total := m.groupCounts(item.groupID)
		name := m.groupDisplayName(item.groupID)
		msg := fmt.Sprintf("Group: %s · Space toggles all %d %s", name, total, pluralWord(total, "repo", "repos"))
		if m.searchQuery != "" {
			msg += " in group (not only matches)"
		}
		return statusBarBG.Render(m.hline(" "+secondaryText.Render(truncate(msg, m.width-2)), "", m.width))
	}
	repo, idx := m.repoByID(item.repoID)
	if idx < 0 {
		return m.hline(" "+secondaryText.Render("Path: —"), "", m.width)
	}
	prefix := "Path: "
	pathText := truncate(repo.Path, m.width-len(prefix)-2)
	return statusBarBG.Render(m.hline(" "+secondaryText.Render(prefix)+pathText, "", m.width))
}

// statsText renders "+A -D" in green and red.
func statsText(s git.Stats) string {
	return additionText.Render("+"+itoa(s.Additions)) + " " +
		deletionText.Render("-"+itoa(s.Deletions))
}

// renderSummary рисует компактную панель итогов по всем выбранным репозиториям.
func (m Model) renderSummary() string {
	w := m.lineW()

	var files, additions, deletions int
	missing := 0
	for i := range m.repos {
		r := &m.repos[i]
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

	head := m.hline(accentText.Render(" SUMMARY"), secondaryText.Render("HEAD · Staged + Unstaged + Untracked "), w)

	var left string
	if w < 62 {
		left = fmt.Sprintf(" Sel: %s  Files: %d  %s",
			accentText.Render(itoa(m.selectedCount())),
			files,
			statsText(git.Stats{Additions: additions, Deletions: deletions}))
	} else {
		left = fmt.Sprintf(" Repositories: %s   Changed files: %d   Changes: %s",
			accentText.Render(itoa(m.selectedCount())),
			files,
			statsText(git.Stats{Additions: additions, Deletions: deletions}))
	}

	var hints []string
	if hidden := m.hiddenSelectedCount(); hidden > 0 {
		hints = append(hints, partialText.Render(fmt.Sprintf("%d hidden", hidden)))
	}
	if missing > 0 {
		hints = append(hints, secondaryText.Render(fmt.Sprintf("%d not loaded", missing)))
	}
	right := ""
	if len(hints) > 0 {
		right = strings.Join(hints, secondaryText.Render(" · ")) + " "
	}

	row := m.hline(left, right, w)
	return boxBorder.Render(head + "\n" + row)
}

// statusLine рисует визуально выделенную строку состояния с явным бейджем
// текущего этапа копирования или последнего результата.
func (m Model) statusLine() string {
	badge := " READY "
	badgeColor := colSecondary
	text := m.statusText
	textStyle := secondaryText

	switch m.copying {
	case copyCollecting:
		badge = " COLLECTING "
		badgeColor = colAccent
		text = fmt.Sprintf("Collecting fresh changes from %s…", repoWord(m.selectedCount()))
		textStyle = accentText
	case copyConfirming:
		badge = " CONFIRM "
		badgeColor = colPartial
		text = "Sensitive-file confirmation required."
		textStyle = partialText
	case copyWriting:
		badge = " WRITING "
		badgeColor = colAccent
		text = "Writing combined diff to clipboard…"
		textStyle = accentText
	default:
		switch m.statusKind {
		case statusSuccess:
			badge = " SUCCESS "
			badgeColor = colAddition
			textStyle = additionText
		case statusError:
			badge = " ERROR "
			badgeColor = colDeletion
			textStyle = deletionText
		case statusNoSelection:
			badge = " NO SELECTION "
			badgeColor = colPartial
			textStyle = partialText
		case statusNoChanges:
			badge = " NO CHANGES "
			badgeColor = colSecondary
			textStyle = secondaryText
		case statusCancelled:
			badge = " CANCELLED "
			badgeColor = colPartial
			textStyle = partialText
		case statusInfo:
			badge = " INFO "
			badgeColor = colAccent
			textStyle = secondaryText
		}
	}

	badgeRendered := lipgloss.NewStyle().
		Foreground(colBackground).
		Background(badgeColor).
		Bold(true).
		Render(badge)

	budget := m.width - lipgloss.Width(badgeRendered) - 3
	if budget < 4 {
		budget = 4
	}
	content := badgeRendered + " " + textStyle.Render(truncate(text, budget))
	return statusBarBG.Render(padRight(content, m.width))
}

// shortcutsLine renders the essential footer key hints for the current mode.
func (m Model) shortcutsLine() string {
	var text string
	switch m.mode {
	case modeSearch:
		text = "Type to filter   Enter Keep filter   Esc Clear & exit"
	case modeAdd:
		if m.addFocus == addFocusGroup {
			text = "↑↓/←→ Group   Shift+Tab Path   Enter Add   Esc Cancel"
		} else {
			text = "↑↓ Select   Tab Complete/Open   Shift+Tab Group   Ctrl+V Paste   Enter Add   Esc Cancel"
		}
	case modeCreateGroup:
		text = "Enter Create   Esc Cancel"
	case modeRenameGroup:
		text = "Enter Rename   Esc Cancel"
	case modeMoveRepo:
		text = "↑↓ Choose group   Enter Move   Esc Cancel"
	case modeConfirmRemove:
		text = "Enter Remove   Esc Cancel"
	case modeConfirmDeleteGroup:
		text = "Enter Delete group   Esc Cancel"
	case modeConfirmCopy:
		text = "Enter Copy anyway   Esc Cancel"
	case modeHelp:
		text = "Esc / ? / Enter Close help"
	default:
		text = "↑↓ Nav  Space Sel  a Add  d Del  g Group  m Move  / Search  c Copy  ? Help  q Quit"
	}
	return m.hline(" "+secondaryText.Render(truncate(text, m.width-2)), "", m.width)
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
	maxW := 66
	if m.contentW() < maxW {
		maxW = m.contentW()
	}

	var lines []string
	switch m.mode {
	case modeAdd:
		lines = m.renderAddDialogLines(maxW)
	case modeCreateGroup:
		lines = m.renderGroupInputDialogLines(" CREATE GROUP", "Enter Create · Esc Cancel", maxW)
	case modeRenameGroup:
		lines = m.renderGroupInputDialogLines(" RENAME GROUP", "Enter Rename · Esc Cancel", maxW)
	case modeMoveRepo:
		lines = m.renderMoveDialogLines(maxW)
	case modeConfirmDeleteGroup:
		name := "?"
		moved := 0
		if g, idx := m.groupByID(m.deleteGroupID); idx >= 0 {
			name = truncate(g.Name, maxW-20)
			_, moved = m.groupCounts(g.ID)
		}
		lines = append(lines,
			deletionText.Render(" DELETE GROUP"),
			"",
			fmt.Sprintf(" Delete group %s?", name),
			secondaryText.Render(fmt.Sprintf(" %s will move to Ungrouped.", repoWord(moved))),
			secondaryText.Render(" Files on disk are not touched."),
			"",
			secondaryText.Render(" Enter Delete · Esc Cancel"))
	case modeConfirmRemove:
		name := "?"
		if repo, idx := m.repoByID(m.removeRepoID); idx >= 0 {
			name = truncate(baseName(repo.Path), maxW-22)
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
			partialText.Render(" SENSITIVE FILES IN DIFF"),
			"",
			fmt.Sprintf(" Ready to copy %s · %d %s · %s",
				repoWord(m.pending.includedCount),
				m.pending.fileCount,
				pluralWord(m.pending.fileCount, "file", "files"),
				formatBytes(m.pending.byteCount)),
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
	case modeHelp:
		lines = m.renderHelpDialogLines(maxW)
	default:
		return ""
	}

	width := maxW + 2
	for i, line := range lines {
		lines[i] = padRight(line, width)
	}
	return boxBorder.Render(strings.Join(lines, "\n"))
}

func (m Model) renderAddDialogLines(maxW int) []string {
	groupName := m.groupDisplayName(m.groupIDByOptionIdx(m.addGroupIdx))
	pathFocused := m.addFocus == addFocusPath
	groupFocused := m.addFocus == addFocusGroup

	pathLabel := secondaryText.Render("  Path:")
	if pathFocused {
		pathLabel = accentText.Bold(true).Render("❯ Path:")
	}

	groupText := "◀ " + truncate(groupName, maxW-18) + " ▶"
	var groupLine string
	if groupFocused {
		groupLine = accentText.Bold(true).Render("❯ Group: ") +
			withBG(accentText.Bold(true), true, focusStyle).Render(" "+groupText+" ")
	} else {
		groupLine = secondaryText.Render("  Group: ") + accentText.Render(groupText)
	}

	lines := []string{
		accentText.Render(" ADD REPOSITORY"),
		"",
		pathLabel,
		" " + m.input.View(),
		groupLine,
	}

	if m.validating {
		lines = append(lines, " "+accentText.Render("Validating path…"))
	} else if m.addErr != "" {
		lines = append(lines, " "+deletionText.Render(truncate(m.addErr, maxW-2)))
	}

	// Постоянно видимый список каталогов стабильной высоты.
	vis := m.maxCompleteRows()
	total := len(m.completeMatches)
	headerRight := ""
	if total > vis {
		headerRight = fmt.Sprintf("%d-%d/%d ", m.completeOffset+1, m.completeOffset+vis, total)
	} else if m.completeMatchCount > 0 {
		headerRight = fmt.Sprintf("%d %s ", m.completeMatchCount, pluralWord(m.completeMatchCount, "dir", "dirs"))
	}
	lines = append(lines, m.hline(" "+secondaryText.Render("Directories:"), secondaryText.Render(headerRight), maxW+2))

	showBar := total > vis
	rowW := maxW - 2
	if showBar {
		rowW = maxW - 3
	}

	var dirRows []string
	if m.completeNote != "" {
		dirRows = append(dirRows, padRight("  "+secondaryText.Render(truncate(m.completeNote, rowW-4)), rowW))
	} else if total == 0 && m.completeRaw == "" {
		dirRows = append(dirRows, padRight("  "+secondaryText.Render("Loading…"), rowW))
	} else if total == 0 {
		dirRows = append(dirRows, padRight("  "+secondaryText.Render("No directories found."), rowW))
	} else {
		end := m.completeOffset + vis
		if end > total {
			end = total
		}
		for idx := m.completeOffset; idx < end; idx++ {
			entry := m.completeMatches[idx]
			selected := pathFocused && idx == m.completeIndex
			marker := "  "
			label := entry.Name
			if entry.IsParent {
				label = "../ (parent)"
			}
			tag := ""
			if entry.IsGitRepo {
				tag = " [git]"
			}
			labelMax := rowW - 4 - len(tag)
			if labelMax < 4 {
				labelMax = 4
			}
			label = truncate(label, labelMax)
			if selected {
				marker = "❯ "
				fg := accentText.Bold(true)
				if entry.IsParent {
					fg = partialText.Bold(true)
				}
				left := withBG(accentText, true, focusStyle).Render(marker) +
					withBG(fg, true, focusStyle).Render(label)
				right := ""
				if entry.IsGitRepo {
					right = withBG(additionText, true, focusStyle).Render("[git] ")
				}
				dirRows = append(dirRows, m.hlineBG(left, right, rowW, focusStyle))
			} else {
				fg := lipgloss.NewStyle().Foreground(colPrimary)
				if entry.IsParent {
					fg = secondaryText
				}
				if !pathFocused {
					fg = secondaryText
				}
				left := marker + fg.Render(label)
				right := ""
				if entry.IsGitRepo {
					right = additionText.Render("[git] ")
				}
				dirRows = append(dirRows, m.hline(left, right, rowW))
			}
		}
		// Спокойная подсказка при пустом каталоге или отсутствии совпадений.
		if m.completeMatchCount == 0 && len(dirRows) < vis {
			emptyHint := "(empty directory)"
			if !strings.HasSuffix(strings.TrimSpace(m.input.Value()), "/") && strings.TrimSpace(m.input.Value()) != "" {
				emptyHint = "(no matching directories)"
			}
			dirRows = append(dirRows, padRight("  "+secondaryText.Render(emptyHint), rowW))
		}
	}

	for len(dirRows) < vis {
		dirRows = append(dirRows, strings.Repeat(" ", rowW))
	}

	if showBar {
		thumbStart, thumbLen := scrollbarGeometry(vis, m.completeOffset, vis, total)
		for i, dr := range dirRows {
			bar := lipgloss.NewStyle().Foreground(colBorder).Render("│")
			if i >= thumbStart && i < thumbStart+thumbLen {
				bar = lipgloss.NewStyle().Foreground(colAccent).Render("┃")
			}
			lines = append(lines, " "+dr+" "+bar)
		}
	} else {
		for _, dr := range dirRows {
			lines = append(lines, " "+dr)
		}
	}

	hint := " ↑↓ Move · Tab Open · Shift+Tab Group · Ctrl+V Paste · Esc Close"
	if groupFocused {
		hint = " ↑↓/←→ Group · Shift+Tab Path · Enter Add · Esc Close"
	}
	lines = append(lines, "", secondaryText.Render(truncate(hint, maxW)))
	return lines
}

func (m Model) renderGroupInputDialogLines(title, hint string, maxW int) []string {
	lines := []string{
		accentText.Render(title),
		"",
		" " + m.groupInput.View(),
	}
	if m.groupErr != "" {
		lines = append(lines, " "+deletionText.Render(truncate(m.groupErr, maxW-2)))
	}
	lines = append(lines, "", secondaryText.Render(" "+hint))
	return lines
}

func (m Model) renderMoveDialogLines(maxW int) []string {
	repoName := "?"
	currentGroup := ungroupedID
	if repo, idx := m.repoByID(m.moveRepoID); idx >= 0 {
		repoName = truncate(baseName(repo.Path), maxW-24)
		currentGroup = m.effectiveGroupID(repo.GroupID)
	}
	lines := []string{
		accentText.Render(" MOVE REPOSITORY"),
		secondaryText.Render(" Move " + repoName + " to:"),
		"",
	}
	totalOpts := len(m.groups) + 1
	maxRows := m.height - 11
	if maxRows < 3 {
		maxRows = 3
	}
	start := 0
	if totalOpts > maxRows {
		start = m.moveGroupIdx - maxRows/2
		if start < 0 {
			start = 0
		}
		if start+maxRows > totalOpts {
			start = totalOpts - maxRows
		}
	}
	end := start + maxRows
	if end > totalOpts {
		end = totalOpts
	}
	if start > 0 {
		lines = append(lines, secondaryText.Render("   ↑ more above"))
	}
	for i := start; i < end; i++ {
		id := m.groupIDByOptionIdx(i)
		label := m.groupDisplayName(id)
		if id == currentGroup {
			label += " (current)"
		}
		marker := "   "
		style := lipgloss.NewStyle().Foreground(colPrimary)
		if i == m.moveGroupIdx {
			marker = " ❯ "
			style = accentText.Bold(true)
		}
		lines = append(lines, style.Render(marker+truncate(label, maxW-6)))
	}
	if end < totalOpts {
		lines = append(lines, secondaryText.Render("   ↓ more below"))
	}
	lines = append(lines, "", secondaryText.Render(" ↑↓ Select · Enter Move · Esc Cancel"))
	return lines
}

func (m Model) renderHelpDialogLines(maxW int) []string {
	rows := []string{
		" ↑/↓, j/k (о/л)   Move cursor",
		" PgUp/PgDn        Page up / down",
		" Home / End       First / last item",
		" ← / →            Collapse / expand group",
		" Space            Toggle repo or entire group",
		" a (ф)            Add repo (Tab/Shift+Tab/Ctrl+V)",
		" d (в)            Remove repo or delete group",
		" g (п)            Create group",
		" F2               Rename focused group",
		" m (ь)            Move repository to group",
		" / (.)            Search (name, path, group)",
		" r (к)            Refresh repository info",
		" c (с)            Copy selected diffs",
		" ?                Toggle this help",
		" Esc / Ctrl+C     Cancel dialog / exit search",
		" q (й)            Quit",
	}
	lines := []string{
		accentText.Render(" KEYBOARD SHORTCUTS"),
		"",
	}
	// Ограничиваем высоту справки, чтобы диалог всегда помещался в 80x24.
	maxRows := m.height - 8
	if maxRows < 6 {
		maxRows = 6
	}
	if len(rows) > maxRows {
		rows = rows[:maxRows]
	}
	for _, r := range rows {
		lines = append(lines, truncate(r, maxW-2))
	}
	lines = append(lines, "", secondaryText.Render(" Esc / ? / Enter Close"))
	return lines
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
// управляющие символы удаляются.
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
// символы из текста перед выводом в терминал.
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
