package tui

import "unicode"

// A menu holds the same selection as the underlying list. As in the rename
// dialog, refresh results wait until the user has acted on that selection.
func (m *ManagerModel) menuActions() []command {
	actions := m.actions()
	if n := len(actions); n > 0 && actions[n-1].name == "quit" {
		actions = actions[:n-1]
	}
	// Keep local actions at the top and destructive actions last.
	at := len(actions)
	for at > 0 && (actions[at-1].name == "delete" || actions[at-1].name == "forget" || actions[at-1].name == "archive") {
		at--
	}
	list := append([]command{}, actions[:at]...)
	if !m.details {
		list = append(list, command{"scope", "s", "Filter"})
		if m.scopeCounts[m.scope] > 0 {
			label := "Collapse All"
			if m.allFolded() {
				label = "Expand All"
			}
			list = append(list, command{"fold-all", "z", label})
		}
	}
	// Keep indices stable if an in-flight refresh ends while the menu is open.
	if m.opts.OnRefresh != nil {
		list = append(list, command{"refresh", "^R", "Refresh"})
	}
	list = append(list, command{"quit", "q", "Close Explorer"})
	return append(list, actions[at:]...)
}

func (m *ManagerModel) openMenu() {
	if m.mode == modeNormal && m.current() != nil && len(m.menuActions()) != 0 {
		m.menuIndex, m.mode = 0, modeActions
	}
}

func (m *ManagerModel) menuMove(delta int) {
	n := int(scopeCount)
	if m.mode != modeScope {
		n = len(m.menuActions())
	}
	m.menuIndex = max(0, min(m.menuIndex+delta, n-1))
}

func (m *ManagerModel) handleMenuKey(ev Event) (ManagerResult, bool) {
	items := m.menuActions()
	switch ev.Key {
	case KeyEsc, KeyCtrlD:
		m.endInput()
	case KeyCtrlR:
		return m.chooseMenu("refresh", rect{})
	case KeyHome, KeyPgUp:
		m.menuIndex = 0
	case KeyEnd, KeyPgDn:
		m.menuMove(len(items))
	case KeyUp, KeyShiftTab:
		m.menuMove(-1)
	case KeyDown, KeyTab:
		m.menuMove(1)
	case KeyEnter:
		if m.menuIndex < len(items) {
			return m.chooseMenu(items[m.menuIndex].name, rect{})
		}
	case KeyRune:
		switch unicode.ToLower(ev.Rune) {
		case '?':
			m.endInput()
		case 'j':
			m.menuMove(1)
		case 'k':
			m.menuMove(-1)
		default:
			key := string(unicode.ToLower(ev.Rune))
			if ev.Rune == ' ' {
				key = "Space"
			}
			for _, item := range items {
				if item.key == key {
					return m.chooseMenu(item.name, rect{})
				}
			}
		}
	}
	return ManagerResult{}, false
}

func (m *ManagerModel) chooseMenu(action string, trigger rect) (ManagerResult, bool) {
	if action == "cancel" {
		m.endInput()
		return ManagerResult{}, false
	}
	for _, item := range m.menuActions() {
		if item.name == action {
			m.endInput()
			switch action {
			case "fold-all":
				m.toggleAll()
			case "scope":
				m.openScopes()
			case "refresh":
				m.requestRefresh()
			default:
				if action == "delete" || action == "forget" {
					m.trigger = trigger
				}
				return m.dispatch(action)
			}
			break
		}
	}
	return ManagerResult{}, false
}

func (m *ManagerModel) openScopes() {
	m.menuIndex, m.mode = int(m.scope), modeScope
}

func (m *ManagerModel) chooseScope(scope Scope) {
	m.endInput()
	m.setScope(scope)
}

func (m *ManagerModel) handleScopeKey(ev Event) {
	switch ev.Key {
	case KeyEsc, KeyCtrlD:
		m.endInput()
	case KeyUp, KeyShiftTab:
		m.menuMove(-1)
	case KeyDown, KeyTab:
		m.menuMove(1)
	case KeyHome, KeyPgUp:
		m.menuIndex = 0
	case KeyEnd, KeyPgDn:
		m.menuIndex = int(scopeCount) - 1
	case KeyEnter:
		m.chooseScope(Scope(m.menuIndex))
	case KeyRune:
		switch ev.Rune {
		case 'q', 's':
			m.endInput()
		case 'j':
			m.menuMove(1)
		case 'k':
			m.menuMove(-1)
		case '1', '2', '3', '4':
			m.chooseScope(Scope(ev.Rune - '1'))
		}
	}
}
