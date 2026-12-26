// Package tui содержит интерфейс Bubble Tea: список репозиториев,
// диалоги и управление операциями обновления и копирования.
package tui

import (
	"fmt"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"diffhub/internal/clipboard"
	"diffhub/internal/config"
	"diffhub/internal/git"
)

// Version отображается в заголовке интерфейса.
const Version = "v0.1.0"

// Геометрия строки репозитория: три строки текста и пустая строка
// между соседними строками списка.
const (
	rowLines   = 3
	rowSpacing = 1
)

// Палитра в стиле Catppuccin.
var (
	colBackground = lipgloss.Color("#151820")
	colPrimary    = lipgloss.Color("#CAD3F5")
	colSecondary  = lipgloss.Color("#939AB7")
	colAccent     = lipgloss.Color("#8AADF4")
	colBranch     = lipgloss.Color("#C6A0F6")
	colAddition   = lipgloss.Color("#A6DA95")
	colDeletion   = lipgloss.Color("#ED8796")
	colBorder     = lipgloss.Color("#485064")
	colSelectedBG = lipgloss.Color("#263247")
)

type mode int

const (
	modeList mode = iota
	modeAdd
	modeConfirmRemove
	modeConfirmCopy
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
	statusSuccess
	statusError
)

// repoRow — одна строка списка: путь, отметка выбора и метаданные.
type repoRow struct {
	Path     string
	Selected bool
	Info     *git.RepoInfo
	Err      error
}

// pendingCopy — подготовленный результат, ожидающий подтверждения
// из-за чувствительных файлов.
type pendingCopy struct {
	combined string
	count    int
	files    []string
}

type repoInfoMsg struct {
	index int
	info  git.RepoInfo
	err   error
}

// refreshBatchMsg доставляет результаты обновления одной партии.
// seq позволяет отбрасывать устаревшие партии.
type refreshBatchMsg struct {
	seq     int
	results []repoInfoMsg
}

type repoValidatedMsg struct {
	seq  int
	root string
	err  error
}

type copyPreparedMsg struct {
	diffs   []git.RepoDiff
	err     error
	errRepo string
}

type copyDoneMsg struct {
	count int
	err   error
}

// Model — состояние интерфейса DiffHub.
type Model struct {
	rows        []repoRow
	cursor      int
	offset      int
	width       int
	height      int
	mode        mode
	input       textinput.Model
	removeIndex int
	pending     pendingCopy
	copying     copyState
	statusText  string
	statusKind  statusKind
	// validating блокирует повторные Enter, пока идёт проверка пути,
	// чтобы не запускались перекрывающиеся валидации.
	validating bool

	// refreshSeq и addSeq защищают от устаревших асинхронных
	// результатов: сообщения со старым номером отбрасываются.
	refreshSeq int
	addSeq     int

	validateFn func(string) (string, error)
	infoFn     func(string) (git.RepoInfo, error)
	collectFn  func(string) (git.RepoDiff, error)
	copyFn     func(string) error
}

// New создаёт модель с указанной конфигурацией.
func New(cfg config.Config) *Model {
	input := textinput.New()
	input.Placeholder = "/path/to/repository"
	input.Prompt = "> "
	input.SetWidth(48)

	m := &Model{
		rows:       make([]repoRow, 0, len(cfg.Repositories)),
		refreshSeq: 1,
		input:      input,
		validateFn: git.Validate,
		infoFn:     git.Info,
		collectFn:  git.Collect,
		copyFn:     clipboard.Copy,
	}
	for _, r := range cfg.Repositories {
		m.rows = append(m.rows, repoRow{Path: r.Path, Selected: r.Selected})
	}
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
		m.clampScroll()
		return m, nil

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

	case copyPreparedMsg:
		return m.handleCopyPrepared(msg)

	case copyDoneMsg:
		return m.handleCopyDone(msg)

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// applyRepoInfo применяет результат обновления к строке, если она
// всё ещё соответствует репозиторию из результата.
func (m *Model) applyRepoInfo(msg repoInfoMsg) {
	if msg.index < 0 || msg.index >= len(m.rows) {
		return
	}
	row := &m.rows[msg.index]
	if msg.info.Root != "" && row.Path != msg.info.Root {
		return
	}
	if msg.err != nil {
		row.Err = msg.err
		row.Info = nil
		return
	}
	info := msg.info
	row.Err = nil
	row.Info = &info
}

// handleRepoValidated завершает добавление репозитория. Результат
// относится только к текущему диалогу добавления.
func (m *Model) handleRepoValidated(msg repoValidatedMsg) (tea.Model, tea.Cmd) {
	m.validating = false
	if m.mode != modeAdd || msg.seq != m.addSeq {
		return m, nil
	}
	m.mode = modeList
	m.input.Blur()

	if msg.err != nil {
		m.setStatus(statusError, "Add failed: "+msg.err.Error())
		return m, nil
	}
	for i := range m.rows {
		if m.rows[i].Path == msg.root {
			m.setStatus(statusError, fmt.Sprintf("%s is already registered", baseName(msg.root)))
			return m, nil
		}
	}
	m.rows = append(m.rows, repoRow{Path: msg.root, Selected: true})
	m.cursor = len(m.rows) - 1
	m.clampScroll()
	m.setStatus(statusSuccess, "Added "+baseName(msg.root))
	m.persist()
	return m, m.startRefresh()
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
		m.setStatus(statusInfo, "No repository is selected.")
		return m, nil
	}

	combined := git.Combine(msg.diffs)
	if combined == "" {
		m.copying = copyIdle
		m.setStatus(statusInfo, "No changes to copy.")
		return m, nil
	}

	var sensitive []string
	for _, d := range msg.diffs {
		sensitive = append(sensitive, git.SensitiveFiles(d.ChangedPaths)...)
	}
	if len(sensitive) > 0 {
		// Результат уже собран; считаем включённые репозитории сейчас,
		// потому что после подтверждения пересчитывать будет поздно.
		m.pending = pendingCopy{combined: combined, count: git.IncludeCount(msg.diffs), files: sensitive}
		m.copying = copyConfirming
		m.mode = modeConfirmCopy
		return m, nil
	}

	m.copying = copyWriting
	return m, copyNowCmd(m.copyFn, combined, git.IncludeCount(msg.diffs))
}

// handleCopyDone завершает операцию копирования. Устаревшие
// результаты (после отмены) не могут изменить состояние.
func (m *Model) handleCopyDone(msg copyDoneMsg) (tea.Model, tea.Cmd) {
	if m.copying != copyWriting {
		return m, nil
	}
	m.copying = copyIdle
	if msg.err != nil {
		m.setStatus(statusError, "Clipboard error: "+clipboard.FormatError(msg.err))
		return m, nil
	}
	m.setStatus(statusSuccess, fmt.Sprintf("Copied changes from %d repositories to the clipboard.", msg.count))
	return m, m.startRefresh()
}

// persist синхронно и атомарно сохраняет конфигурацию. Синхронность
// гарантирует, что последнее состояние переживёт немедленный выход.
func (m *Model) persist() {
	err := config.Save(m.config())
	if err != nil {
		m.setStatus(statusError, "Config save failed: "+err.Error())
	}
}

// config собирает текущее состояние списка для сохранения.
func (m *Model) config() config.Config {
	var cfg config.Config
	for _, row := range m.rows {
		cfg.Repositories = append(cfg.Repositories, config.Repository{
			Path:     row.Path,
			Selected: row.Selected,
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
		index int
		path  string
	}
	targets := make([]target, len(m.rows))
	for i, row := range m.rows {
		targets[i] = target{index: i, path: row.Path}
	}
	infoFn := m.infoFn
	return func() tea.Msg {
		results := make([]repoInfoMsg, 0, len(targets))
		for _, t := range targets {
			info, err := infoFn(t.path)
			results = append(results, repoInfoMsg{index: t.index, info: info, err: err})
		}
		return refreshBatchMsg{seq: seq, results: results}
	}
}

// startCopyCmd собирает свежие полные патчи выбранных репозиториев
// в порядке списка. При ошибке сбор прерывается, частичный результат
// не возвращается.
func (m *Model) startCopyCmd() tea.Cmd {
	roots := make([]string, 0, len(m.rows))
	for _, row := range m.rows {
		if row.Selected {
			roots = append(roots, row.Path)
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
func copyNowCmd(copyFn func(string) error, text string, count int) tea.Cmd {
	return func() tea.Msg {
		err := copyFn(text)
		return copyDoneMsg{count: count, err: err}
	}
}

// handleKey обрабатывает нажатия клавиш с учётом текущего режима.
func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		if m.mode == modeList {
			return m.handleQuitRequest()
		}
		m.closeDialog()
		return m, nil
	}

	switch m.mode {
	case modeAdd:
		return m.handleAddKey(msg)
	case modeConfirmRemove:
		return m.handleConfirmRemoveKey(msg)
	case modeConfirmCopy:
		return m.handleConfirmCopyKey(msg)
	}
	return m.handleListKey(msg)
}

// handleQuitRequest обрабатывает выход из режима списка. Пока идёт
// запись в буфер обмена, выход не выполняется: запись уже началась
// и не может быть отменена. Пользователь может выйти сразу после
// её завершения.
func (m *Model) handleQuitRequest() (tea.Model, tea.Cmd) {
	if m.copying == copyWriting {
		m.setStatus(statusInfo, "Finishing clipboard copy…")
		return m, nil
	}
	return m, tea.Quit
}

func (m *Model) handleListKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m.handleQuitRequest()
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
		m.clampScroll()
	case "down", "j":
		if m.cursor < len(m.rows)-1 {
			m.cursor++
		}
		m.clampScroll()
	case " ", "space":
		if len(m.rows) > 0 {
			m.rows[m.cursor].Selected = !m.rows[m.cursor].Selected
			m.persist()
		}
	case "a":
		if m.copyBusy() {
			m.setStatus(statusInfo, "Copy in progress…")
			return m, nil
		}
		m.addSeq++
		m.mode = modeAdd
		m.input.Reset()
		m.input.SetValue("")
		// Ширина ввода подстраивается под терминал, чтобы диалог
		// не выходил за его границы на малых размерах.
		inputW := m.contentW() - 8
		if inputW > 48 {
			inputW = 48
		}
		if inputW < 10 {
			inputW = 10
		}
		m.input.SetWidth(inputW)
		return m, m.input.Focus()
	case "d":
		if len(m.rows) == 0 {
			return m, nil
		}
		if m.copyBusy() {
			m.setStatus(statusInfo, "Copy in progress…")
			return m, nil
		}
		m.removeIndex = m.cursor
		m.mode = modeConfirmRemove
	case "r":
		m.setStatus(statusNone, "")
		return m, m.startRefresh()
	case "c":
		return m.handleCopyKey()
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
	if len(m.rows) == 0 {
		m.setStatus(statusInfo, "No repositories registered.")
		return m, nil
	}
	if m.selectedCount() == 0 {
		m.setStatus(statusInfo, "No repository is selected.")
		return m, nil
	}
	m.copying = copyCollecting
	m.setStatus(statusNone, "")
	return m, m.startCopyCmd()
}

func (m *Model) handleAddKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		raw := m.input.Value()
		if raw == "" {
			m.closeDialog()
			return m, nil
		}
		// Пока проверка предыдущего ввода не вернулась, новую не стартуем.
		if m.validating {
			return m, nil
		}
		m.validating = true
		validateFn := m.validateFn
		seq := m.addSeq
		return m, func() tea.Msg {
			root, err := validateFn(raw)
			return repoValidatedMsg{seq: seq, root: root, err: err}
		}
	case "esc":
		m.closeDialog()
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m *Model) handleConfirmRemoveKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		idx := m.removeIndex
		if idx < 0 || idx >= len(m.rows) {
			m.closeDialog()
			return m, nil
		}
		name := baseName(m.rows[idx].Path)
		m.rows = append(m.rows[:idx], m.rows[idx+1:]...)
		if m.cursor >= len(m.rows) && m.cursor > 0 {
			m.cursor = len(m.rows) - 1
		}
		m.clampScroll()
		m.mode = modeList
		m.removeIndex = 0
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
		combined, count := m.pending.combined, m.pending.count
		m.pending = pendingCopy{}
		m.mode = modeList
		m.copying = copyWriting
		m.setStatus(statusNone, "")
		return m, copyNowCmd(m.copyFn, combined, count)
	case "esc":
		m.closeDialog()
	}
	return m, nil
}

// closeDialog закрывает текущий диалог. Отмена подтверждения
// чувствительных файлов отменяет копирование целиком: после отмены
// не остаётся запланированных операций, способных изменить буфер.
func (m *Model) closeDialog() {
	if m.mode == modeConfirmCopy {
		m.copying = copyIdle
		m.pending = pendingCopy{}
		m.setStatus(statusInfo, "Copy cancelled.")
	}
	m.mode = modeList
	m.removeIndex = 0
	m.validating = false
	m.input.Blur()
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
	for _, row := range m.rows {
		if row.Selected {
			n++
		}
	}
	return n
}

// clampScroll удерживает курсор в видимом окне списка.
func (m *Model) clampScroll() {
	if m.width == 0 || m.height == 0 {
		return
	}
	visible := m.visibleRows()
	if visible < 1 {
		visible = 1
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+visible {
		m.offset = m.cursor - visible + 1
	}
	if max := len(m.rows) - visible; m.offset > max {
		if max < 0 {
			max = 0
		}
		m.offset = max
	}
}
