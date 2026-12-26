// Package tui содержит интерфейс Bubble Tea: дерево групп и репозиториев,
// поиск, диалоги и управление операциями обновления и копирования.
package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"diffhub/internal/clipboard"
	"diffhub/internal/config"
	"diffhub/internal/git"
)

// Version отображается в заголовке интерфейса.
const Version = "v0.2.0"

// Высота строки репозитория: две строки текста без пустых разделителей.
const repoRowLines = 2

// Палитра в стиле Catppuccin Macchiato.
var (
	colBackground = lipgloss.Color("#151820")
	colPrimary    = lipgloss.Color("#CAD3F5")
	colSecondary  = lipgloss.Color("#939AB7")
	colAccent     = lipgloss.Color("#8AADF4")
	colBranch     = lipgloss.Color("#C6A0F6")
	colAddition   = lipgloss.Color("#A6DA95")
	colDeletion   = lipgloss.Color("#ED8796")
	colPartial    = lipgloss.Color("#EED49F")
	colBorder     = lipgloss.Color("#485064")
	colSelectedBG = lipgloss.Color("#263247")
	colStatusBG   = lipgloss.Color("#1E222E")
)

type mode int

const (
	modeList mode = iota
	modeSearch
	modeAdd
	modeConfirmRemove
	modeConfirmCopy
	modeCreateGroup
	modeRenameGroup
	modeConfirmDeleteGroup
	modeMoveRepo
	modeHelp
)

// copyState — этап операции копирования. Копирование считается активным
// на этапах сбора и записи; во время подтверждения активен диалог.
type copyState int

const (
	copyIdle copyState = iota
	copyCollecting
	copyConfirming
	copyWriting
)

type statusKind int

const (
	statusNone statusKind = iota
	statusInfo
	statusNoSelection
	statusNoChanges
	statusCancelled
	statusSuccess
	statusError
)

// repoState — внутреннее состояние зарегистрированного репозитория
// с постоянным идентификатором, не зависящим от позиции в списке.
type repoState struct {
	ID       string
	Path     string
	GroupID  string
	Selected bool
	Info     *git.RepoInfo
	Err      error
}

// pendingCopy — подготовленный результат, ожидающий подтверждения
// из-за чувствительных файлов.
type pendingCopy struct {
	combined      string
	includedCount int
	selectedCount int
	fileCount     int
	byteCount     int
	files         []string
}

type repoInfoMsg struct {
	repoID string
	root   string
	info   git.RepoInfo
	err    error
}

// refreshBatchMsg доставляет результаты обновления одной партии.
// seq позволяет отбрасывать устаревшие партии.
type refreshBatchMsg struct {
	seq     int
	results []repoInfoMsg
}

type repoValidatedMsg struct {
	seq     int
	root    string
	groupID string
	err     error
}

// addFocusTarget задаёт активный элемент внутри диалога Add repository.
type addFocusTarget int

const (
	addFocusPath addFocusTarget = iota
	addFocusGroup
)

type dirCompleteMsg struct {
	seq      int
	raw      string
	applyTab bool
	result   completionResult
	err      error
}

type clipboardReadMsg struct {
	seq  int
	text string
	err  error
}

type copyPreparedMsg struct {
	diffs   []git.RepoDiff
	err     error
	errRepo string
}

type copyDoneMsg struct {
	includedCount int
	selectedCount int
	fileCount     int
	byteCount     int
	err           error
}

// Model — состояние интерфейса DiffHub.
type Model struct {
	groups         []config.Group
	repos          []repoState
	collapsed      map[string]bool
	savedCollapsed map[string]bool
	items          []treeItem
	cursor         int
	offset         int
	width          int
	height         int
	mode           mode

	// Поиск и фильтрация.
	searchQuery string
	searchInput textinput.Model
	searching   bool // true, если был сохранён снимок collapsed для восстановления

	// Поля ввода диалогов.
	input              textinput.Model
	addFocus           addFocusTarget
	addGroupIdx        int // индекс среди [Ungrouped, groups...]
	addErr             string
	completeMatches    []completionEntry
	completeIndex      int
	completeOffset     int
	completeRaw        string
	completeCommon     string
	completeSingle     string
	completeMatchCount int
	completeNote       string
	groupInput         textinput.Model
	groupErr           string
	renameGroupID      string
	deleteGroupID      string
	removeRepoID       string
	moveRepoID         string
	moveGroupIdx       int

	pending    pendingCopy
	copying    copyState
	statusText string
	statusKind statusKind

	// validating блокирует повторные Enter, пока идёт проверка пути,
	// чтобы не запускались перекрывающиеся валидации.
	validating bool

	// Счётчики последовательностей защищают от устаревших асинхронных результатов.
	repoSeq     int
	refreshSeq  int
	addSeq      int
	completeSeq int
	pasteSeq    int

	validateFn func(string) (string, error)
	infoFn     func(string) (git.RepoInfo, error)
	collectFn  func(string) (git.RepoDiff, error)
	copyFn     func(string) error
	pasteFn    func() (string, error)
	completeFn func(string) (completionResult, error)
}

// New создаёт модель с указанной конфигурацией.
func New(cfg config.Config) *Model {
	input := textinput.New()
	input.Placeholder = "/path/to/repository"
	input.Prompt = "> "
	input.SetWidth(48)

	groupInput := textinput.New()
	groupInput.Placeholder = "Group name"
	groupInput.Prompt = "> "
	groupInput.SetWidth(40)

	searchInput := textinput.New()
	searchInput.Placeholder = "Filter by name, path or group…"
	searchInput.Prompt = "/ "
	searchInput.SetWidth(40)

	m := &Model{
		groups:      make([]config.Group, len(cfg.Groups)),
		repos:       make([]repoState, 0, len(cfg.Repositories)),
		collapsed:   make(map[string]bool),
		refreshSeq:  1,
		input:       input,
		groupInput:  groupInput,
		searchInput: searchInput,
		validateFn:  git.Validate,
		infoFn:      git.Info,
		collectFn:   git.Collect,
		copyFn:      clipboard.Copy,
		pasteFn:     clipboard.Read,
		completeFn:  completeDirs,
	}
	copy(m.groups, cfg.Groups)
	for _, r := range cfg.Repositories {
		m.repos = append(m.repos, repoState{
			ID:       m.nextRepoID(),
			Path:     r.Path,
			GroupID:  r.GroupID,
			Selected: r.Selected,
		})
	}
	m.rebuildItems()
	return m
}

// Init запускает первичное обновление информации о репозиториях.
func (m *Model) Init() tea.Cmd {
	return m.refreshCmd(m.refreshSeq)
}

// Update обрабатывает сообщения Bubble Tea. Устаревшие результаты
// асинхронных операций отбрасываются до изменения состояния.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeInputs()
		m.clampScroll()
		return m, nil

	case tea.MouseWheelMsg:
		if m.mode == modeList {
			return m.handleMouseWheel(msg)
		}
		return m, nil

	case tea.PasteMsg:
		return m.handlePaste(msg.Content)

	case repoInfoMsg:
		m.applyRepoInfo(msg)
		return m, nil

	case refreshBatchMsg:
		if msg.seq < m.refreshSeq {
			return m, nil
		}
		for _, res := range msg.results {
			m.applyRepoInfo(res)
		}
		return m, nil

	case repoValidatedMsg:
		return m.handleRepoValidated(msg)

	case dirCompleteMsg:
		return m.handleDirComplete(msg)

	case clipboardReadMsg:
		return m.handleClipboardRead(msg)

	case copyPreparedMsg:
		return m.handleCopyPrepared(msg)

	case copyDoneMsg:
		return m.handleCopyDone(msg)

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// applyRepoInfo применяет результат обновления по стабильному ID репозитория.
func (m *Model) applyRepoInfo(msg repoInfoMsg) {
	repo, idx := m.repoByID(msg.repoID)
	if idx < 0 {
		return
	}
	if msg.root != "" && repo.Path != msg.root {
		return
	}
	if msg.info.Root != "" && repo.Path != msg.info.Root {
		return
	}
	if msg.err != nil {
		repo.Err = msg.err
		repo.Info = nil
		return
	}
	info := msg.info
	repo.Err = nil
	repo.Info = &info
}

// handleRepoValidated завершает добавление репозитория. При ошибке диалог
// остаётся открытым, а введённый пользователем текст сохраняется.
func (m *Model) handleRepoValidated(msg repoValidatedMsg) (tea.Model, tea.Cmd) {
	if m.mode != modeAdd || msg.seq != m.addSeq {
		return m, nil
	}
	m.validating = false

	if msg.err != nil {
		m.addErr = msg.err.Error()
		return m, m.input.Focus()
	}
	for i := range m.repos {
		if m.repos[i].Path == msg.root {
			m.addErr = fmt.Sprintf("%s is already registered", baseName(msg.root))
			return m, m.input.Focus()
		}
	}

	groupID := m.effectiveGroupID(msg.groupID)
	newRepo := repoState{
		ID:       m.nextRepoID(),
		Path:     msg.root,
		GroupID:  groupID,
		Selected: true,
	}
	m.repos = append(m.repos, newRepo)
	// Если целевая группа была свёрнута, раскрываем её, чтобы новый репозиторий был виден.
	if groupID != ungroupedID {
		delete(m.collapsed, groupID)
	} else {
		delete(m.collapsed, ungroupedID)
	}

	m.mode = modeList
	m.addErr = ""
	m.clearCompletion()
	m.input.Blur()
	m.rebuildItems()
	focused := m.focusRepo(newRepo.ID)

	if focused {
		m.setStatus(statusSuccess, "Added "+baseName(msg.root))
	} else {
		m.setStatus(statusSuccess, "Added "+baseName(msg.root)+" (hidden by current filter)")
	}
	m.persist()
	return m, m.startRefresh()
}

// handleDirComplete обновляет постоянный список каталогов в диалоге Add.
// Навигация по обычным каталогам никогда не выставляет addErr: ошибки
// валидации появляются только после нажатия Enter.
func (m *Model) handleDirComplete(msg dirCompleteMsg) (tea.Model, tea.Cmd) {
	if m.mode != modeAdd || msg.seq != m.completeSeq {
		return m, nil
	}
	if msg.err != nil {
		m.completeMatches = nil
		m.completeIndex = 0
		m.completeOffset = 0
		m.completeRaw = msg.raw
		m.completeCommon = ""
		m.completeSingle = ""
		m.completeMatchCount = 0
		m.completeNote = "Directory not found."
		return m, nil
	}

	res := msg.result
	m.completeMatches = res.Entries
	m.completeRaw = msg.raw
	m.completeCommon = res.Common
	m.completeSingle = res.SingleMatch
	m.completeMatchCount = res.MatchCount
	m.completeNote = ""
	m.completeIndex = res.DefaultIdx
	if m.completeIndex < 0 || m.completeIndex >= len(m.completeMatches) {
		m.completeIndex = 0
	}
	m.completeOffset = 0
	m.clampCompleteScroll()

	if msg.applyTab {
		return m, m.applyTabCompletion()
	}
	return m, nil
}

// applyTabCompletion выполняет шаг автодополнения или открывает выбранный
// каталог. Список при этом остаётся открытым и сразу обновляется.
func (m *Model) applyTabCompletion() tea.Cmd {
	cur := m.input.Value()
	if !strings.HasSuffix(cur, "/") {
		if m.completeMatchCount == 1 && m.completeSingle != "" {
			m.setInputValueEnd(m.completeSingle)
			return m.startCompleteCmd(m.completeSingle, false)
		}
		if m.completeCommon != "" && len(m.completeCommon) > len(cur) && strings.HasPrefix(m.completeCommon, cur) {
			m.setInputValueEnd(m.completeCommon)
			return m.startCompleteCmd(m.completeCommon, false)
		}
	}
	if len(m.completeMatches) > 0 && m.completeIndex >= 0 && m.completeIndex < len(m.completeMatches) {
		chosen := m.completeMatches[m.completeIndex].Path
		m.setInputValueEnd(chosen)
		return m.startCompleteCmd(chosen, false)
	}
	return nil
}

// handleClipboardRead вставляет текст из системного буфера обмена в поле пути
// и сразу обновляет список каталогов.
func (m *Model) handleClipboardRead(msg clipboardReadMsg) (tea.Model, tea.Cmd) {
	if m.mode != modeAdd || msg.seq != m.pasteSeq {
		return m, nil
	}
	if msg.err != nil {
		m.addErr = "Paste failed: " + clipboard.FormatError(msg.err)
		return m, nil
	}
	clean := sanitizePastedPath(msg.text)
	if clean == "" {
		m.addErr = "Clipboard is empty."
		return m, nil
	}
	m.addErr = ""
	m.insertIntoPathInput(clean)
	return m, m.startCompleteCmd(m.input.Value(), false)
}

// handlePaste обрабатывает событие вставки терминала (bracketed paste).
func (m *Model) handlePaste(content string) (tea.Model, tea.Cmd) {
	switch m.mode {
	case modeAdd:
		clean := sanitizePastedPath(content)
		if clean == "" {
			return m, nil
		}
		m.addErr = ""
		m.insertIntoPathInput(clean)
		return m, m.startCompleteCmd(m.input.Value(), false)
	case modeCreateGroup, modeRenameGroup:
		clean := sanitizePastedPath(content)
		if clean == "" {
			return m, nil
		}
		m.groupErr = ""
		m.groupInput.SetValue(insertAtCursor(m.groupInput.Value(), m.groupInput.Position(), clean))
		m.groupInput.SetCursor(len([]rune(m.groupInput.Value())))
		return m, nil
	case modeSearch:
		clean := sanitizePastedPath(content)
		if clean == "" {
			return m, nil
		}
		m.searchInput.SetValue(insertAtCursor(m.searchInput.Value(), m.searchInput.Position(), clean))
		m.searchInput.SetCursor(len([]rune(m.searchInput.Value())))
		m.applySearch(m.searchInput.Value())
		return m, nil
	}
	return m, nil
}

// handleCopyPrepared обрабатывает собранные патчи. Копирование должно
// быть активным, иначе результат устарел и отбрасывается.
func (m *Model) handleCopyPrepared(msg copyPreparedMsg) (tea.Model, tea.Cmd) {
	if m.copying != copyCollecting {
		return m, nil
	}
	if msg.err != nil {
		m.copying = copyIdle
		m.setStatus(statusError, fmt.Sprintf("Copy failed: %s: %v", msg.errRepo, msg.err))
		return m, nil
	}
	if len(msg.diffs) == 0 {
		m.copying = copyIdle
		m.setStatus(statusNoSelection, "No repository is selected.")
		return m, nil
	}

	combined := git.Combine(msg.diffs)
	if combined == "" {
		m.copying = copyIdle
		m.setStatus(statusNoChanges, fmt.Sprintf("No changes to copy (checked %s). Clipboard unchanged.", repoWord(len(msg.diffs))))
		return m, nil
	}

	includedCount := git.IncludeCount(msg.diffs)
	selectedCount := len(msg.diffs)
	fileCount := 0
	var sensitive []string
	for _, d := range msg.diffs {
		if d.Patch != "" {
			fileCount += d.Stats.ChangedFiles
		}
		sensitive = append(sensitive, git.SensitiveFiles(d.ChangedPaths)...)
	}
	byteCount := len(combined)

	if len(sensitive) > 0 {
		m.pending = pendingCopy{
			combined:      combined,
			includedCount: includedCount,
			selectedCount: selectedCount,
			fileCount:     fileCount,
			byteCount:     byteCount,
			files:         sensitive,
		}
		m.copying = copyConfirming
		m.mode = modeConfirmCopy
		return m, nil
	}

	m.copying = copyWriting
	return m, copyNowCmd(m.copyFn, combined, includedCount, selectedCount, fileCount, byteCount)
}

// handleCopyDone завершает операцию копирования. Успех показывается только
// после успешного возврата бэкенда буфера обмена.
func (m *Model) handleCopyDone(msg copyDoneMsg) (tea.Model, tea.Cmd) {
	if m.copying != copyWriting {
		return m, nil
	}
	m.copying = copyIdle
	if msg.err != nil {
		m.setStatus(statusError, "Clipboard error: "+clipboard.FormatError(msg.err))
		return m, nil
	}
	m.setStatus(statusSuccess, formatCopySuccess(msg.includedCount, msg.selectedCount, msg.fileCount, msg.byteCount))
	return m, m.startRefresh()
}

// persist синхронно и атомарно сохраняет конфигурацию. Синхронность
// гарантирует, что последнее состояние переживёт немедленный выход.
func (m *Model) persist() {
	if err := config.Save(m.config()); err != nil {
		m.setStatus(statusError, "Config save failed: "+err.Error())
	}
}

// config собирает текущее состояние групп и репозиториев для сохранения.
func (m *Model) config() config.Config {
	cfg := config.Config{
		Groups:       make([]config.Group, len(m.groups)),
		Repositories: make([]config.Repository, 0, len(m.repos)),
	}
	copy(cfg.Groups, m.groups)
	for _, r := range m.repos {
		cfg.Repositories = append(cfg.Repositories, config.Repository{
			Path:     r.Path,
			Selected: r.Selected,
			GroupID:  r.GroupID,
		})
	}
	return cfg
}

// startRefresh начинает новое обновление информации, увеличивая
// номер партии, чтобы старые результаты стали устаревшими.
func (m *Model) startRefresh() tea.Cmd {
	m.refreshSeq++
	return m.refreshCmd(m.refreshSeq)
}

// refreshCmd собирает метаданные всех репозиториев одной командой.
// Используется лёгкая операция git.Info: полный патч здесь не нужен.
func (m *Model) refreshCmd(seq int) tea.Cmd {
	type target struct {
		repoID string
		path   string
	}
	targets := make([]target, len(m.repos))
	for i, r := range m.repos {
		targets[i] = target{repoID: r.ID, path: r.Path}
	}
	infoFn := m.infoFn
	return func() tea.Msg {
		results := make([]repoInfoMsg, 0, len(targets))
		for _, t := range targets {
			info, err := infoFn(t.path)
			results = append(results, repoInfoMsg{
				repoID: t.repoID,
				root:   t.path,
				info:   info,
				err:    err,
			})
		}
		return refreshBatchMsg{seq: seq, results: results}
	}
}

// startCopyCmd собирает свежие полные патчи всех выбранных репозиториев
// в сохранённом порядке (включая скрытые фильтром или свёрнутой группой).
func (m *Model) startCopyCmd() tea.Cmd {
	roots := make([]string, 0, len(m.repos))
	for _, r := range m.repos {
		if r.Selected {
			roots = append(roots, r.Path)
		}
	}
	collectFn := m.collectFn
	return func() tea.Msg {
		diffs := make([]git.RepoDiff, 0, len(roots))
		for _, root := range roots {
			diff, err := collectFn(root)
			if err != nil {
				return copyPreparedMsg{err: err, errRepo: baseName(root)}
			}
			diffs = append(diffs, diff)
		}
		return copyPreparedMsg{diffs: diffs}
	}
}

// copyNowCmd записывает подготовленный текст в буфер обмена.
func copyNowCmd(copyFn func(string) error, text string, included, selected, files, bytes int) tea.Cmd {
	return func() tea.Msg {
		err := copyFn(text)
		return copyDoneMsg{
			includedCount: included,
			selectedCount: selected,
			fileCount:     files,
			byteCount:     bytes,
			err:           err,
		}
	}
}

// handleKey обрабатывает нажатия клавиш с учётом текущего режима.
func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		if m.mode == modeList {
			return m.handleQuitRequest()
		}
		m.closeDialog()
		return m, nil
	}

	switch m.mode {
	case modeSearch:
		return m.handleSearchKey(msg)
	case modeAdd:
		return m.handleAddKey(msg)
	case modeConfirmRemove:
		return m.handleConfirmRemoveKey(msg)
	case modeConfirmCopy:
		return m.handleConfirmCopyKey(msg)
	case modeCreateGroup:
		return m.handleCreateGroupKey(msg)
	case modeRenameGroup:
		return m.handleRenameGroupKey(msg)
	case modeConfirmDeleteGroup:
		return m.handleConfirmDeleteGroupKey(msg)
	case modeMoveRepo:
		return m.handleMoveRepoKey(msg)
	case modeHelp:
		return m.handleHelpKey(msg)
	}
	return m.handleListKey(msg)
}

// handleQuitRequest обрабатывает выход из режима списка. Пока идёт
// запись в буфер обмена, выход не выполняется.
func (m *Model) handleQuitRequest() (tea.Model, tea.Cmd) {
	if m.copying == copyWriting {
		m.setStatus(statusInfo, "Finishing clipboard copy…")
		return m, nil
	}
	return m, tea.Quit
}

func (m *Model) handleListKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch lookupListAction(msg) {
	case actionQuit:
		return m.handleQuitRequest()
	case actionUp:
		if m.cursor > 0 {
			m.cursor--
		}
		m.clampScroll()
	case actionDown:
		if m.cursor < len(m.items)-1 {
			m.cursor++
		}
		m.clampScroll()
	case actionHome:
		m.cursor = 0
		m.clampScroll()
	case actionEnd:
		if len(m.items) > 0 {
			m.cursor = len(m.items) - 1
		}
		m.clampScroll()
	case actionPageUp:
		step := m.visibleItemCount(m.offset)
		if step < 1 {
			step = 1
		}
		m.cursor -= step
		if m.cursor < 0 {
			m.cursor = 0
		}
		m.clampScroll()
	case actionPageDown:
		step := m.visibleItemCount(m.offset)
		if step < 1 {
			step = 1
		}
		m.cursor += step
		if m.cursor >= len(m.items) {
			m.cursor = len(m.items) - 1
		}
		if m.cursor < 0 {
			m.cursor = 0
		}
		m.clampScroll()
	case actionCollapse:
		m.handleCollapseKey()
	case actionExpand:
		m.handleExpandKey()
	case actionEnter:
		if item, ok := m.currentItem(); ok && item.kind == itemGroup && m.searchQuery == "" {
			if m.collapsed[item.groupID] {
				delete(m.collapsed, item.groupID)
			} else {
				m.collapsed[item.groupID] = true
			}
			m.rebuildItems()
		}
	case actionToggle:
		m.handleToggleSelection()
	case actionAdd:
		return m.openAddDialog()
	case actionRemove:
		return m.openRemoveDialog()
	case actionRefresh:
		m.setStatus(statusInfo, "Refreshing repository info…")
		return m, m.startRefresh()
	case actionCopy:
		return m.handleCopyKey()
	case actionCreateGroup:
		return m.openCreateGroupDialog()
	case actionRenameGroup:
		return m.openRenameGroupDialog()
	case actionMoveRepo:
		return m.openMoveRepoDialog()
	case actionSearch:
		return m.openSearch()
	case actionHelp:
		m.mode = modeHelp
	case actionEscape:
		if m.searchQuery != "" {
			m.exitAndClearSearch()
		}
	}
	return m, nil
}

func (m *Model) handleCollapseKey() {
	item, ok := m.currentItem()
	if !ok || m.searchQuery != "" {
		return
	}
	if item.kind == itemGroup {
		if !m.collapsed[item.groupID] {
			m.collapsed[item.groupID] = true
			m.rebuildItems()
		}
		return
	}
	// Стрелка влево на репозитории переводит фокус на заголовок его группы.
	if len(m.groups) > 0 {
		m.focusGroup(item.groupID)
	}
}

func (m *Model) handleExpandKey() {
	item, ok := m.currentItem()
	if !ok || m.searchQuery != "" {
		return
	}
	if item.kind == itemGroup && m.collapsed[item.groupID] {
		delete(m.collapsed, item.groupID)
		m.rebuildItems()
	}
}

func (m *Model) handleToggleSelection() {
	item, ok := m.currentItem()
	if !ok {
		return
	}
	if item.kind == itemRepo {
		repo, idx := m.repoByID(item.repoID)
		if idx < 0 {
			return
		}
		repo.Selected = !repo.Selected
		m.persist()
		return
	}

	// Space на группе переключает все репозитории группы (даже скрытые фильтром)
	// и сохраняет конфигурацию одним атомарным вызовом.
	selected, total := m.groupCounts(item.groupID)
	if total == 0 {
		m.setStatus(statusInfo, fmt.Sprintf("Group %s has no repositories.", m.groupDisplayName(item.groupID)))
		return
	}
	targetSelected := selected < total
	for i := range m.repos {
		if m.effectiveGroupID(m.repos[i].GroupID) == item.groupID {
			m.repos[i].Selected = targetSelected
		}
	}
	m.persist()
	if m.statusKind == statusError {
		return
	}
	actionWord := "Deselected"
	if targetSelected {
		actionWord = "Selected"
	}
	m.setStatus(statusInfo, fmt.Sprintf("%s all %d in %s", actionWord, total, m.groupDisplayName(item.groupID)))
}

func (m *Model) handleMouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	if len(m.items) == 0 {
		return m, nil
	}
	switch msg.Mouse().Button {
	case tea.MouseWheelUp:
		if m.offset > 0 {
			m.offset--
		} else if m.cursor > 0 {
			m.cursor--
		}
		visible := m.visibleItemCount(m.offset)
		if m.cursor >= m.offset+visible {
			m.cursor = m.offset + visible - 1
		}
		if m.cursor < 0 {
			m.cursor = 0
		}
	case tea.MouseWheelDown:
		visible := m.visibleItemCount(m.offset)
		if m.offset+visible < len(m.items) {
			m.offset++
		} else if m.cursor < len(m.items)-1 {
			m.cursor++
		}
		if m.cursor < m.offset {
			m.cursor = m.offset
		}
		m.clampScroll()
	}
	return m, nil
}

// handleCopyKey запускает копирование с проверками: операция не должна
// перекрываться с другой активной копией.
func (m *Model) handleCopyKey() (tea.Model, tea.Cmd) {
	if m.copying != copyIdle {
		m.setStatus(statusInfo, "Copy in progress…")
		return m, nil
	}
	if len(m.repos) == 0 {
		m.setStatus(statusNoSelection, "No repositories registered.")
		return m, nil
	}
	if m.selectedCount() == 0 {
		m.setStatus(statusNoSelection, "No repository is selected.")
		return m, nil
	}
	m.copying = copyCollecting
	m.setStatus(statusInfo, fmt.Sprintf("Collecting changes from %s…", repoWord(m.selectedCount())))
	return m, m.startCopyCmd()
}

func (m *Model) openAddDialog() (tea.Model, tea.Cmd) {
	if m.copyBusy() {
		m.setStatus(statusInfo, "Copy in progress…")
		return m, nil
	}
	m.addSeq++
	m.completeSeq++
	m.pasteSeq++
	m.mode = modeAdd
	m.addFocus = addFocusPath
	m.validating = false
	m.addErr = ""
	m.clearCompletion()
	m.input.Reset()
	startPath := initialAddPath()
	m.setInputValueEnd(startPath)
	m.addGroupIdx = 0
	// По умолчанию предлагаем группу текущего элемента под курсором.
	if item, ok := m.currentItem(); ok && item.groupID != ungroupedID {
		if _, idx := m.groupByID(item.groupID); idx >= 0 {
			m.addGroupIdx = idx + 1
		}
	}
	m.resizeInputs()
	return m, tea.Batch(m.input.Focus(), m.startCompleteCmd(startPath, false))
}

func (m *Model) openRemoveDialog() (tea.Model, tea.Cmd) {
	item, ok := m.currentItem()
	if !ok {
		return m, nil
	}
	if m.copyBusy() {
		m.setStatus(statusInfo, "Copy in progress…")
		return m, nil
	}
	if item.kind == itemGroup {
		if item.groupID == ungroupedID {
			m.setStatus(statusInfo, "Ungrouped section cannot be deleted.")
			return m, nil
		}
		m.deleteGroupID = item.groupID
		m.mode = modeConfirmDeleteGroup
		return m, nil
	}
	m.removeRepoID = item.repoID
	m.mode = modeConfirmRemove
	return m, nil
}

func (m *Model) openCreateGroupDialog() (tea.Model, tea.Cmd) {
	if m.copyBusy() {
		m.setStatus(statusInfo, "Copy in progress…")
		return m, nil
	}
	m.mode = modeCreateGroup
	m.groupErr = ""
	m.groupInput.Reset()
	m.groupInput.SetValue("")
	m.resizeInputs()
	return m, m.groupInput.Focus()
}

func (m *Model) openRenameGroupDialog() (tea.Model, tea.Cmd) {
	item, ok := m.currentItem()
	if !ok || item.kind != itemGroup {
		m.setStatus(statusInfo, "Focus a group to rename it with F2.")
		return m, nil
	}
	if item.groupID == ungroupedID {
		m.setStatus(statusInfo, "Ungrouped section cannot be renamed.")
		return m, nil
	}
	g, idx := m.groupByID(item.groupID)
	if idx < 0 {
		return m, nil
	}
	m.mode = modeRenameGroup
	m.renameGroupID = g.ID
	m.groupErr = ""
	m.groupInput.Reset()
	m.groupInput.SetValue(g.Name)
	m.groupInput.SetCursor(len([]rune(g.Name)))
	m.resizeInputs()
	return m, m.groupInput.Focus()
}

func (m *Model) openMoveRepoDialog() (tea.Model, tea.Cmd) {
	item, ok := m.currentItem()
	if !ok || item.kind != itemRepo {
		m.setStatus(statusInfo, "Focus a repository to move it.")
		return m, nil
	}
	repo, idx := m.repoByID(item.repoID)
	if idx < 0 {
		return m, nil
	}
	m.mode = modeMoveRepo
	m.moveRepoID = repo.ID
	m.moveGroupIdx = 0
	eff := m.effectiveGroupID(repo.GroupID)
	if eff != ungroupedID {
		if _, gIdx := m.groupByID(eff); gIdx >= 0 {
			m.moveGroupIdx = gIdx + 1
		}
	}
	return m, nil
}

func (m *Model) openSearch() (tea.Model, tea.Cmd) {
	if !m.searching {
		m.savedCollapsed = copyCollapsedState(m.collapsed)
		m.searching = true
	}
	m.mode = modeSearch
	m.searchInput.SetValue(m.searchQuery)
	m.searchInput.SetCursor(len([]rune(m.searchQuery)))
	m.resizeInputs()
	return m, m.searchInput.Focus()
}

func (m *Model) applySearch(query string) {
	m.searchQuery = query
	m.rebuildItems()
}

func (m *Model) exitAndClearSearch() {
	m.searchQuery = ""
	m.searchInput.SetValue("")
	m.searchInput.Blur()
	if m.searching {
		m.collapsed = copyCollapsedState(m.savedCollapsed)
		m.savedCollapsed = nil
		m.searching = false
	}
	m.mode = modeList
	m.rebuildItems()
}

func (m *Model) handleSearchKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.exitAndClearSearch()
		return m, nil
	case "enter":
		// Enter возвращает фокус в список, оставляя фильтр активным.
		m.mode = modeList
		m.searchInput.Blur()
		if strings.TrimSpace(m.searchQuery) == "" && m.searching {
			m.exitAndClearSearch()
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.searchInput, cmd = m.searchInput.Update(msg)
	m.applySearch(m.searchInput.Value())
	return m, cmd
}

func (m *Model) handleAddKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	optionsLen := len(m.groups) + 1
	switch msg.String() {
	case "esc":
		m.closeDialog()
		return m, nil
	case "shift+tab":
		if m.addFocus == addFocusPath {
			m.addFocus = addFocusGroup
			m.input.Blur()
			return m, nil
		}
		m.addFocus = addFocusPath
		return m, m.input.Focus()
	case "enter":
		raw := strings.TrimSpace(m.input.Value())
		if raw == "" {
			m.addErr = "Please enter a repository path."
			return m, nil
		}
		if m.validating {
			return m, nil
		}
		m.validating = true
		m.addErr = ""
		validateFn := m.validateFn
		seq := m.addSeq
		groupID := m.groupIDByOptionIdx(m.addGroupIdx)
		return m, func() tea.Msg {
			root, err := validateFn(raw)
			return repoValidatedMsg{seq: seq, root: root, groupID: groupID, err: err}
		}
	}

	// При фокусе на выборе группы стрелки переключают целевую группу.
	if m.addFocus == addFocusGroup {
		switch msg.String() {
		case "up", "left":
			if optionsLen > 0 {
				m.addGroupIdx = (m.addGroupIdx - 1 + optionsLen) % optionsLen
			}
		case "down", "right":
			if optionsLen > 0 {
				m.addGroupIdx = (m.addGroupIdx + 1) % optionsLen
			}
		case "tab":
			m.addFocus = addFocusPath
			return m, m.input.Focus()
		}
		return m, nil
	}

	// Фокус на поле пути: навигация по постоянному списку, Tab, вставка и живой ввод.
	switch msg.String() {
	case "up":
		if len(m.completeMatches) > 0 {
			m.completeIndex = (m.completeIndex - 1 + len(m.completeMatches)) % len(m.completeMatches)
			m.clampCompleteScroll()
		}
		return m, nil
	case "down":
		if len(m.completeMatches) > 0 {
			m.completeIndex = (m.completeIndex + 1) % len(m.completeMatches)
			m.clampCompleteScroll()
		}
		return m, nil
	case "tab":
		cur := m.input.Value()
		if m.completeRaw == cur && m.completeNote == "" {
			return m, m.applyTabCompletion()
		}
		return m, m.startCompleteCmd(cur, true)
	case "ctrl+v":
		m.pasteSeq++
		seq := m.pasteSeq
		pasteFn := m.pasteFn
		return m, func() tea.Msg {
			text, err := pasteFn()
			return clipboardReadMsg{seq: seq, text: text, err: err}
		}
	}

	prev := m.input.Value()
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	if m.input.Value() != prev {
		m.addErr = ""
		return m, tea.Batch(cmd, m.startCompleteCmd(m.input.Value(), false))
	}
	return m, cmd
}

func (m *Model) startCompleteCmd(raw string, applyTab bool) tea.Cmd {
	m.completeSeq++
	seq := m.completeSeq
	completeFn := m.completeFn
	return func() tea.Msg {
		res, err := completeFn(raw)
		return dirCompleteMsg{seq: seq, raw: raw, applyTab: applyTab, result: res, err: err}
	}
}

func (m *Model) handleCreateGroupKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.closeDialog()
		return m, nil
	case "enter":
		cfg := m.config()
		g, err := cfg.CreateGroup(m.groupInput.Value())
		if err != nil {
			m.groupErr = err.Error()
			return m, nil
		}
		m.groups = cfg.Groups
		m.mode = modeList
		m.groupErr = ""
		m.groupInput.Blur()
		m.rebuildItems()
		m.focusGroup(g.ID)
		m.setStatus(statusSuccess, "Created group "+g.Name)
		m.persist()
		return m, nil
	}
	prev := m.groupInput.Value()
	var cmd tea.Cmd
	m.groupInput, cmd = m.groupInput.Update(msg)
	if m.groupInput.Value() != prev {
		m.groupErr = ""
	}
	return m, cmd
}

func (m *Model) handleRenameGroupKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.closeDialog()
		return m, nil
	case "enter":
		cfg := m.config()
		if err := cfg.RenameGroup(m.renameGroupID, m.groupInput.Value()); err != nil {
			m.groupErr = err.Error()
			return m, nil
		}
		newName := strings.TrimSpace(m.groupInput.Value())
		m.groups = cfg.Groups
		m.mode = modeList
		m.groupErr = ""
		id := m.renameGroupID
		m.renameGroupID = ""
		m.groupInput.Blur()
		m.rebuildItems()
		m.focusGroup(id)
		m.setStatus(statusSuccess, "Renamed group to "+newName)
		m.persist()
		return m, nil
	}
	prev := m.groupInput.Value()
	var cmd tea.Cmd
	m.groupInput, cmd = m.groupInput.Update(msg)
	if m.groupInput.Value() != prev {
		m.groupErr = ""
	}
	return m, cmd
}

func (m *Model) handleConfirmDeleteGroupKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		g, idx := m.groupByID(m.deleteGroupID)
		if idx < 0 {
			m.closeDialog()
			return m, nil
		}
		name := g.Name
		moved := 0
		for i := range m.repos {
			if m.repos[i].GroupID == g.ID {
				m.repos[i].GroupID = ungroupedID
				moved++
			}
		}
		m.groups = append(m.groups[:idx], m.groups[idx+1:]...)
		delete(m.collapsed, g.ID)
		m.mode = modeList
		m.deleteGroupID = ""
		m.rebuildItems()
		if moved > 0 {
			m.setStatus(statusSuccess, fmt.Sprintf("Deleted group %s (%s moved to Ungrouped)", name, repoWord(moved)))
		} else {
			m.setStatus(statusSuccess, "Deleted group "+name)
		}
		m.persist()
	case "esc":
		m.closeDialog()
	}
	return m, nil
}

func (m *Model) handleMoveRepoKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	optionsLen := len(m.groups) + 1
	switch lookupMoveAction(msg) {
	case actionUp:
		m.moveGroupIdx = (m.moveGroupIdx - 1 + optionsLen) % optionsLen
	case actionDown:
		m.moveGroupIdx = (m.moveGroupIdx + 1) % optionsLen
	case actionHome:
		m.moveGroupIdx = 0
	case actionEnd:
		m.moveGroupIdx = optionsLen - 1
	case actionEnter:
		repo, idx := m.repoByID(m.moveRepoID)
		if idx < 0 {
			m.closeDialog()
			return m, nil
		}
		targetID := m.groupIDByOptionIdx(m.moveGroupIdx)
		repo.GroupID = targetID
		delete(m.collapsed, targetID)
		m.mode = modeList
		m.moveRepoID = ""
		m.rebuildItems()
		m.focusRepo(repo.ID)
		m.setStatus(statusSuccess, fmt.Sprintf("Moved %s to %s", baseName(repo.Path), m.groupDisplayName(targetID)))
		m.persist()
	case actionEscape:
		m.closeDialog()
	}
	return m, nil
}

func (m *Model) handleConfirmRemoveKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		repo, idx := m.repoByID(m.removeRepoID)
		if idx < 0 {
			m.closeDialog()
			return m, nil
		}
		name := baseName(repo.Path)
		m.repos = append(m.repos[:idx], m.repos[idx+1:]...)
		m.mode = modeList
		m.removeRepoID = ""
		m.rebuildItems()
		m.setStatus(statusSuccess, "Removed "+name+" (files on disk are untouched)")
		m.persist()
	case "esc":
		m.closeDialog()
	}
	return m, nil
}

func (m *Model) handleConfirmCopyKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		p := m.pending
		m.pending = pendingCopy{}
		m.mode = modeList
		m.copying = copyWriting
		m.setStatus(statusInfo, "Writing combined diff to clipboard…")
		return m, copyNowCmd(m.copyFn, p.combined, p.includedCount, p.selectedCount, p.fileCount, p.byteCount)
	case "esc":
		m.closeDialog()
	}
	return m, nil
}

func (m *Model) handleHelpKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "enter", "q", "й", "?":
		m.mode = modeList
	}
	return m, nil
}

// closeDialog закрывает текущий диалог и делает устаревшими незавершённые
// запросы автодополнения и вставки.
func (m *Model) closeDialog() {
	if m.mode == modeConfirmCopy {
		m.copying = copyIdle
		m.pending = pendingCopy{}
		m.setStatus(statusCancelled, "Copy cancelled. Clipboard unchanged.")
	}
	if m.mode == modeSearch {
		m.exitAndClearSearch()
		return
	}
	m.mode = modeList
	m.removeRepoID = ""
	m.renameGroupID = ""
	m.deleteGroupID = ""
	m.moveRepoID = ""
	m.validating = false
	m.addErr = ""
	m.groupErr = ""
	m.completeSeq++
	m.pasteSeq++
	m.clearCompletion()
	m.input.Blur()
	m.groupInput.Blur()
	m.searchInput.Blur()
}

func (m *Model) clearCompletion() {
	m.completeMatches = nil
	m.completeIndex = 0
	m.completeOffset = 0
	m.completeRaw = ""
	m.completeCommon = ""
	m.completeSingle = ""
	m.completeMatchCount = 0
	m.completeNote = ""
}

// maxCompleteRows ограничивает высоту выпадающего списка каталогов,
// чтобы диалог Add repository всегда помещался в терминал (включая 80x24).
func (m *Model) maxCompleteRows() int {
	max := 6
	if m.height > 0 {
		budget := m.height - 12
		if budget < max {
			max = budget
		}
	}
	if max < 2 {
		max = 2
	}
	return max
}

// clampCompleteScroll удерживает выбранный вариант автодополнения в видимом окне.
func (m *Model) clampCompleteScroll() {
	total := len(m.completeMatches)
	if total == 0 {
		m.completeIndex = 0
		m.completeOffset = 0
		return
	}
	vis := m.maxCompleteRows()
	if m.completeIndex < 0 {
		m.completeIndex = 0
	}
	if m.completeIndex >= total {
		m.completeIndex = total - 1
	}
	if m.completeIndex < m.completeOffset {
		m.completeOffset = m.completeIndex
	}
	if m.completeIndex >= m.completeOffset+vis {
		m.completeOffset = m.completeIndex - vis + 1
	}
	if maxOff := total - vis; m.completeOffset > maxOff {
		if maxOff < 0 {
			maxOff = 0
		}
		m.completeOffset = maxOff
	}
}

func (m *Model) groupIDByOptionIdx(idx int) string {
	if idx <= 0 || idx-1 >= len(m.groups) {
		return ungroupedID
	}
	return m.groups[idx-1].ID
}

func (m *Model) setInputValueEnd(val string) {
	m.input.SetValue(val)
	m.input.SetCursor(len([]rune(val)))
}

func (m *Model) insertIntoPathInput(text string) {
	updated := insertAtCursor(m.input.Value(), m.input.Position(), text)
	newPos := m.input.Position() + len([]rune(text))
	m.input.SetValue(updated)
	m.input.SetCursor(newPos)
}

func insertAtCursor(current string, pos int, ins string) string {
	runes := []rune(current)
	if pos < 0 {
		pos = 0
	}
	if pos > len(runes) {
		pos = len(runes)
	}
	return string(runes[:pos]) + ins + string(runes[pos:])
}

func (m *Model) resizeInputs() {
	inputW := m.contentW() - 8
	if inputW > 52 {
		inputW = 52
	}
	if inputW < 10 {
		inputW = 10
	}
	m.input.SetWidth(inputW)
	m.groupInput.SetWidth(inputW)
	// Оставляем место под правый индикатор скрытых выбранных репозиториев.
	sw := m.width - 36
	if sw < 10 {
		sw = 10
	}
	m.searchInput.SetWidth(sw)
}

// copyBusy сообщает, идёт ли сбор или запись (этап подтверждения
// защищён самим диалогом).
func (m *Model) copyBusy() bool {
	return m.copying == copyCollecting || m.copying == copyWriting
}

func (m *Model) setStatus(kind statusKind, text string) {
	m.statusKind = kind
	m.statusText = text
}

func (m *Model) selectedCount() int {
	n := 0
	for i := range m.repos {
		if m.repos[i].Selected {
			n++
		}
	}
	return n
}

// visibleItemCount возвращает число элементов дерева, полностью помещающихся
// начиная с индекса start. Гарантирует хотя бы 1 элемент при непустом списке.
func (m *Model) visibleItemCount(start int) int {
	area := m.listAreaHeight()
	if start >= len(m.items) || start < 0 {
		return 0
	}
	used := 0
	count := 0
	for i := start; i < len(m.items); i++ {
		h := m.items[i].height()
		if count > 0 && used+h > area {
			break
		}
		used += h
		count++
	}
	if count < 1 {
		return 1
	}
	return count
}

// clampScroll удерживает курсор полностью видимым в окне списка
// с учётом разной высоты строк (группа — 1 строка, репозиторий — 2 строки).
func (m *Model) clampScroll() {
	if m.width == 0 || m.height == 0 {
		return
	}
	if len(m.items) == 0 {
		m.cursor = 0
		m.offset = 0
		return
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.items) {
		m.cursor = len(m.items) - 1
	}
	if m.offset < 0 {
		m.offset = 0
	}
	if m.offset >= len(m.items) {
		m.offset = len(m.items) - 1
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	for m.offset < m.cursor {
		vis := m.visibleItemCount(m.offset)
		if m.cursor < m.offset+vis {
			break
		}
		m.offset++
	}

	// Убираем лишнее пустое место снизу, если окно позволяет показать больше элементов.
	area := m.listAreaHeight()
	for m.offset > 0 {
		used := 0
		for i := m.offset - 1; i < len(m.items); i++ {
			used += m.items[i].height()
			if used > area {
				break
			}
		}
		if used <= area {
			m.offset--
		} else {
			break
		}
	}
}

func formatCopySuccess(included, selected, files, byteCount int) string {
	repoPart := fmt.Sprintf("%d of %d selected %s", included, selected, pluralWord(selected, "repo", "repos"))
	if included == selected {
		repoPart = fmt.Sprintf("%d %s", included, pluralWord(included, "repo", "repos"))
	}
	return fmt.Sprintf("Copied %s · %d %s · %s",
		repoPart,
		files, pluralWord(files, "file", "files"),
		formatBytes(byteCount))
}

func formatBytes(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KB (%d B)", float64(n)/1024.0, n)
}

func repoWord(n int) string {
	return fmt.Sprintf("%d %s", n, pluralWord(n, "repository", "repositories"))
}

func pluralWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}
