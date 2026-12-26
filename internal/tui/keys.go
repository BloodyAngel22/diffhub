package tui

import tea "charm.land/bubbletea/v2"

// keyAction задаёт команду режима списка после сопоставления клавиш
// с учётом английской и русской раскладок.
type keyAction int

const (
	actionNone keyAction = iota
	actionQuit
	actionUp
	actionDown
	actionPageUp
	actionPageDown
	actionHome
	actionEnd
	actionCollapse
	actionExpand
	actionToggle
	actionEnter
	actionAdd
	actionRemove
	actionRefresh
	actionCopy
	actionCreateGroup
	actionRenameGroup
	actionMoveRepo
	actionSearch
	actionHelp
	actionEscape
)

// listKeyMap хранит единое отображение клавиш командного режима.
// Вызывается только вне текстового ввода, чтобы кириллица в полях
// ввода никогда не нормализовалась.
var listKeyMap = map[string]keyAction{
	"q":      actionQuit,
	"й":      actionQuit,
	"up":     actionUp,
	"k":      actionUp,
	"л":      actionUp,
	"down":   actionDown,
	"j":      actionDown,
	"о":      actionDown,
	"pgup":   actionPageUp,
	"pgdown": actionPageDown,
	"home":   actionHome,
	"end":    actionEnd,
	"left":   actionCollapse,
	"right":  actionExpand,
	" ":      actionToggle,
	"space":  actionToggle,
	"enter":  actionEnter,
	"a":      actionAdd,
	"ф":      actionAdd,
	"d":      actionRemove,
	"в":      actionRemove,
	"r":      actionRefresh,
	"к":      actionRefresh,
	"c":      actionCopy,
	"с":      actionCopy,
	"g":      actionCreateGroup,
	"п":      actionCreateGroup,
	"f2":     actionRenameGroup,
	"m":      actionMoveRepo,
	"ь":      actionMoveRepo,
	"/":      actionSearch,
	".":      actionSearch, // русская раскладка для физической клавиши /
	"?":      actionHelp,
	"esc":    actionEscape,
}

// lookupListAction преобразует нажатие клавиши в команду режима списка.
func lookupListAction(msg tea.KeyPressMsg) keyAction {
	if act, ok := listKeyMap[msg.String()]; ok {
		return act
	}
	return actionNone
}

// lookupMoveAction сопоставляет клавиши навигации в диалоге переноса
// репозитория между группами.
func lookupMoveAction(msg tea.KeyPressMsg) keyAction {
	switch msg.String() {
	case "up", "k", "л":
		return actionUp
	case "down", "j", "о":
		return actionDown
	case "home":
		return actionHome
	case "end":
		return actionEnd
	case "enter":
		return actionEnter
	case "esc":
		return actionEscape
	}
	return actionNone
}
