package tui

import (
	"fmt"
	"strings"

	"diffhub/internal/config"
)

// ungroupedID — идентификатор виртуальной секции Ungrouped.
const ungroupedID = ""

// ungroupedName — отображаемое имя секции репозиториев без группы.
const ungroupedName = "Ungrouped"

type itemKind int

const (
	itemGroup itemKind = iota
	itemRepo
)

// treeItem — один видимый элемент списка (заголовок группы или репозиторий).
// Навигация и курсор всегда работают по treeItem, а не по индексу в repos.
type treeItem struct {
	kind    itemKind
	groupID string // "" для Ungrouped
	repoID  string // заполнен только для itemRepo
}

// groupSelection описывает три состояния выбора группы.
type groupSelection int

const (
	groupSelNone groupSelection = iota
	groupSelPartial
	groupSelAll
)

// itemHeight возвращает число строк терминала для элемента списка.
func (it treeItem) height() int {
	if it.kind == itemGroup {
		return 1
	}
	return repoRowLines
}

// groupDisplayName возвращает имя группы по её ID или "Ungrouped".
func (m *Model) groupDisplayName(groupID string) string {
	if groupID == ungroupedID {
		return ungroupedName
	}
	if g, idx := m.groupByID(groupID); idx >= 0 {
		return g.Name
	}
	return ungroupedName
}

// effectiveGroupID нормализует groupID репозитория: неизвестная группа
// отображается в Ungrouped, чтобы репозиторий никогда не пропадал.
func (m *Model) effectiveGroupID(groupID string) string {
	if groupID == ungroupedID {
		return ungroupedID
	}
	if _, idx := m.groupByID(groupID); idx >= 0 {
		return groupID
	}
	return ungroupedID
}

// repoByID возвращает указатель на репозиторий по его постоянному ID.
func (m *Model) repoByID(id string) (*repoState, int) {
	for i := range m.repos {
		if m.repos[i].ID == id {
			return &m.repos[i], i
		}
	}
	return nil, -1
}

// groupByID возвращает указатель на группу по её постоянному ID.
func (m *Model) groupByID(id string) (*config.Group, int) {
	for i := range m.groups {
		if m.groups[i].ID == id {
			return &m.groups[i], i
		}
	}
	return nil, -1
}

// nextRepoID выдаёт новый постоянный идентификатор репозитория.
func (m *Model) nextRepoID() string {
	m.repoSeq++
	return fmt.Sprintf("repo-%d", m.repoSeq)
}

// currentItem возвращает элемент под курсором, если список не пуст.
func (m *Model) currentItem() (treeItem, bool) {
	if m.cursor < 0 || m.cursor >= len(m.items) {
		return treeItem{}, false
	}
	return m.items[m.cursor], true
}

// groupCounts считает выбранные и все репозитории во всей группе
// (без учёта текущего фильтра поиска).
func (m *Model) groupCounts(groupID string) (selected, total int) {
	for i := range m.repos {
		if m.effectiveGroupID(m.repos[i].GroupID) != groupID {
			continue
		}
		total++
		if m.repos[i].Selected {
			selected++
		}
	}
	return selected, total
}

// groupSelectionState возвращает одно из трёх состояний выбора группы.
func (m *Model) groupSelectionState(groupID string) groupSelection {
	selected, total := m.groupCounts(groupID)
	if total == 0 || selected == 0 {
		return groupSelNone
	}
	if selected == total {
		return groupSelAll
	}
	return groupSelPartial
}

// groupVisibleMatches считает, сколько репозиториев группы видно
// при активном поиске.
func (m *Model) groupVisibleMatches(groupID string) int {
	query := strings.ToLower(strings.TrimSpace(m.searchQuery))
	count := 0
	for i := range m.repos {
		r := &m.repos[i]
		if m.effectiveGroupID(r.GroupID) != groupID {
			continue
		}
		if m.repoMatchesQuery(r, query) {
			count++
		}
	}
	return count
}

// repoMatchesQuery проверяет совпадение по имени, полному пути и имени группы.
func (m *Model) repoMatchesQuery(r *repoState, lowerQuery string) bool {
	if lowerQuery == "" {
		return true
	}
	name := strings.ToLower(baseName(r.Path))
	if strings.Contains(name, lowerQuery) {
		return true
	}
	if strings.Contains(strings.ToLower(r.Path), lowerQuery) {
		return true
	}
	gname := strings.ToLower(m.groupDisplayName(m.effectiveGroupID(r.GroupID)))
	return strings.Contains(gname, lowerQuery)
}

// hiddenSelectedCount возвращает число выбранных репозиториев,
// скрытых текущим фильтром поиска.
func (m *Model) hiddenSelectedCount() int {
	query := strings.ToLower(strings.TrimSpace(m.searchQuery))
	if query == "" {
		return 0
	}
	hidden := 0
	for i := range m.repos {
		if m.repos[i].Selected && !m.repoMatchesQuery(&m.repos[i], query) {
			hidden++
		}
	}
	return hidden
}

// rebuildItems перестраивает видимое дерево с учётом групп, их
// свёрнутости и текущего поискового фильтра. Фокус сохраняется на
// том же логическом элементе (репозитории или группе), если он виден.
func (m *Model) rebuildItems() {
	var prev treeItem
	hasPrev := false
	if cur, ok := m.currentItem(); ok {
		prev = cur
		hasPrev = true
	}
	m.items = m.buildItems()
	if len(m.items) == 0 {
		m.cursor = 0
		m.offset = 0
		return
	}
	if hasPrev {
		if idx := m.findItem(prev); idx >= 0 {
			m.cursor = idx
			m.clampScroll()
			return
		}
	}
	if m.cursor >= len(m.items) {
		m.cursor = len(m.items) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	m.clampScroll()
}

// buildItems формирует плоский список видимых элементов дерева.
func (m *Model) buildItems() []treeItem {
	query := strings.ToLower(strings.TrimSpace(m.searchQuery))
	searching := query != ""

	// Без групп показываем плоский список репозиториев без лишнего заголовка.
	if len(m.groups) == 0 {
		var items []treeItem
		for i := range m.repos {
			r := &m.repos[i]
			if searching && !m.repoMatchesQuery(r, query) {
				continue
			}
			items = append(items, treeItem{
				kind:    itemRepo,
				groupID: ungroupedID,
				repoID:  r.ID,
			})
		}
		return items
	}

	var items []treeItem
	for _, g := range m.groups {
		groupNameMatches := searching && strings.Contains(strings.ToLower(g.Name), query)
		var children []treeItem
		for i := range m.repos {
			r := &m.repos[i]
			if m.effectiveGroupID(r.GroupID) != g.ID {
				continue
			}
			if searching && !m.repoMatchesQuery(r, query) {
				continue
			}
			children = append(children, treeItem{
				kind:    itemRepo,
				groupID: g.ID,
				repoID:  r.ID,
			})
		}

		if searching && len(children) == 0 && !groupNameMatches {
			continue
		}

		items = append(items, treeItem{
			kind:    itemGroup,
			groupID: g.ID,
		})
		// При поиске группы с совпадениями всегда раскрыты, чтобы не прятать результаты.
		if searching || !m.collapsed[g.ID] {
			items = append(items, children...)
		}
	}

	// Секция Ungrouped показывается только когда в ней есть видимые репозитории.
	var ungroupedChildren []treeItem
	hasAnyUngrouped := false
	for i := range m.repos {
		r := &m.repos[i]
		if m.effectiveGroupID(r.GroupID) != ungroupedID {
			continue
		}
		hasAnyUngrouped = true
		if searching && !m.repoMatchesQuery(r, query) {
			continue
		}
		ungroupedChildren = append(ungroupedChildren, treeItem{
			kind:    itemRepo,
			groupID: ungroupedID,
			repoID:  r.ID,
		})
	}
	if hasAnyUngrouped && (!searching || len(ungroupedChildren) > 0) {
		items = append(items, treeItem{
			kind:    itemGroup,
			groupID: ungroupedID,
		})
		if searching || !m.collapsed[ungroupedID] {
			items = append(items, ungroupedChildren...)
		}
	}

	return items
}

// findItem ищет элемент с той же логической идентичностью.
func (m *Model) findItem(target treeItem) int {
	for i, it := range m.items {
		if it.kind != target.kind {
			continue
		}
		if it.kind == itemGroup && it.groupID == target.groupID {
			return i
		}
		if it.kind == itemRepo && it.repoID == target.repoID {
			return i
		}
	}
	return -1
}

// focusRepo переводит курсор на репозиторий по его ID, если он виден.
func (m *Model) focusRepo(repoID string) bool {
	idx := m.findItem(treeItem{kind: itemRepo, repoID: repoID})
	if idx < 0 {
		return false
	}
	m.cursor = idx
	m.clampScroll()
	return true
}

// focusGroup переводит курсор на заголовок группы по её ID, если она видна.
func (m *Model) focusGroup(groupID string) bool {
	idx := m.findItem(treeItem{kind: itemGroup, groupID: groupID})
	if idx < 0 {
		return false
	}
	m.cursor = idx
	m.clampScroll()
	return true
}

// isLastRepoInGroup сообщает, является ли видимый элемент последним
// репозиторием в своей группе, чтобы корректно выбрать символ ├─ или └─.
func (m *Model) isLastRepoInGroup(itemIdx int) bool {
	if itemIdx < 0 || itemIdx >= len(m.items) {
		return true
	}
	if itemIdx+1 >= len(m.items) {
		return true
	}
	next := m.items[itemIdx+1]
	return next.kind != itemRepo || next.groupID != m.items[itemIdx].groupID
}

// copyCollapsedState делает копию карты свёрнутых групп для восстановления
// после завершения поиска.
func copyCollapsedState(src map[string]bool) map[string]bool {
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		if v {
			dst[k] = true
		}
	}
	return dst
}
