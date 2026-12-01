package nativewallet

import (
	"localwallet/internal/derivation"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
	"sort"
	"strconv"
	"strings"
)

func rootKey(root uint32) string    { return strconv.FormatUint(uint64(root), 10) }
func rootPageID(root uint32) string { return "root/" + rootKey(root) }
func rootTitle(root uint32) string {
	if root == 0 {
		return "Main wallet"
	}
	return "Imported " + strconv.FormatUint(uint64(root-model.ImportedGroupStart)+1, 10)
}

func (a *App) accountScopeTitle(account model.Account) string {
	return a.groupScopeTitle(account.GroupIndex())
}

func (a *App) groupScopeTitle(group uint32) string {
	root, _, valid := model.ParseAccountGroup(group)
	if !valid {
		return a.groupTitle(group)
	}
	return rootTitle(root) + " · " + a.groupTitle(group)
}

func (a *App) rootExists(root uint32) bool {
	if root == 0 {
		return true
	}
	for _, account := range a.state.Accounts {
		if account.ImportedGroup == root {
			return true
		}
	}
	return false
}

func (a *App) nextRootAccountIndex(root uint32) (uint32, bool) {
	if a.state.NextAccountIndices != nil {
		next, found := a.state.NextAccountIndices[rootKey(root)]
		return next, found && next < derivation.MaxIndex
	}
	if root == 0 {
		return a.nextAccountIndex()
	}
	if a.state.Revision != "" {
		return 0, false
	}
	var next uint32
	for _, account := range a.state.Accounts {
		if account.ImportedGroup != root {
			continue
		}
		if account.Index >= derivation.MaxIndex-1 {
			return 0, false
		}
		if account.Index >= next {
			next = account.Index + 1
		}
	}
	return next, a.rootExists(root)
}

func (a *App) selectAccountGroup(group uint32) {
	root, _, valid := model.ParseAccountGroup(group)
	if !valid {
		return
	}
	a.active = "group/" + rootKey(group)
	a.fields["root"] = rootKey(root)
	a.fields["group"] = rootKey(group)
	a.fields["group/"+rootKey(root)] = rootKey(group)
}

func (a *App) rootPage(root uint32) webui.Page {
	key := rootKey(root)
	next, available := a.nextRootAccountIndex(root)
	add := a.button("addWalletAccount/"+key, "Add deterministic account", !available || !a.state.RecoveryConfirmed)
	if available {
		add.Tooltip = "Create account index " + rootKey(next) + " under " + rootTitle(root) + ". Existing and archived indices are never reused."
	}
	if _, entered := a.fields["recoverFrom/"+key]; !entered {
		a.fields["recoverFrom/"+key] = "0"
	}
	if _, entered := a.fields["recoverCount/"+key]; !entered {
		a.fields["recoverCount/"+key] = "10"
	}
	page := webui.Page{ID: rootPageID(root), Title: rootTitle(root), Nodes: []webui.Node{
		heading(rootTitle(root)), add,
		heading("Recover deterministic accounts"),
		row(a.entry("recoverFrom/"+key, "Recover indexes from"), a.entry("recoverCount/"+key, "Number of indexes"), a.button("recoverWalletAccounts/"+key, "Recover deterministic accounts", !a.state.RecoveryConfirmed)),
	}}
	if root == 0 {
		page.Nodes = append(page.Nodes, a.button("backupPhrase", "Back up recovery phrase", !a.state.RecoveryConfirmed))
	} else {
		page.Nodes = append(page.Nodes, a.button("backupImportedPhrase/"+key, "Back up imported recovery phrase", !a.state.RecoveryConfirmed))
	}
	return page
}

// appendRootPages represents root ownership separately from deterministic
// account groups. It changes navigation only, never any stored descriptor.
func (a *App) appendRootPages(view *webui.View) {
	roots := map[uint32]bool{0: true}
	for _, account := range a.state.Accounts {
		roots[account.ImportedGroup] = true
	}
	rootList := make([]uint32, 0, len(roots))
	for root := range roots {
		rootList = append(rootList, root)
	}
	sort.Slice(rootList, func(i, j int) bool { return rootList[i] < rootList[j] })
	rootValue, _ := strconv.ParseUint(a.fields["root"], 10, 32)
	root := uint32(rootValue)
	if !roots[root] {
		root = 0
	}
	activeGroup := a.fields["group"]
	if strings.HasPrefix(a.active, "wallet/") {
		if account, ok := a.account(strings.TrimPrefix(a.active, "wallet/")); ok {
			root, activeGroup = account.ImportedGroup, rootKey(account.GroupIndex())
		}
	} else if strings.HasPrefix(a.active, "group/") {
		group, err := strconv.ParseUint(strings.TrimPrefix(a.active, "group/"), 10, 32)
		if groupRoot, _, ok := model.ParseAccountGroup(uint32(group)); err == nil && ok && roots[groupRoot] {
			root, activeGroup = groupRoot, rootKey(uint32(group))
		}
	} else if strings.HasPrefix(a.active, "root/") {
		value, err := strconv.ParseUint(strings.TrimPrefix(a.active, "root/"), 10, 32)
		if err == nil && roots[uint32(value)] {
			root = uint32(value)
			activeGroup = a.fields["group/"+rootKey(root)]
		}
	}
	indexes, seen := []uint32{model.AccountGroupIndex(root, 0)}, map[uint32]bool{model.AccountGroupIndex(root, 0): true}
	for _, account := range a.state.Accounts {
		index := account.GroupIndex()
		if account.ImportedGroup == root && !seen[index] && (!a.groupDeleted(index) || a.fields["showHidden"] == "true") {
			indexes, seen[index] = append(indexes, index), true
		}
	}
	sort.Slice(indexes, func(i, j int) bool {
		_, left, _ := model.ParseAccountGroup(indexes[i])
		_, right, _ := model.ParseAccountGroup(indexes[j])
		return left < right
	})
	position := 0
	for i, index := range indexes {
		if rootKey(index) == activeGroup {
			position = i
			break
		}
	}
	group := indexes[position]
	a.fields["root"], a.fields["group"] = rootKey(root), rootKey(group)
	a.fields["group/"+rootKey(root)] = rootKey(group)
	view.AccountGroupID = "group/" + rootKey(group)
	view.HeaderActions = []webui.Node{a.button("importWallet", "Import", !a.state.RecoveryConfirmed), a.button("nearIntents", "Near intents", !a.state.RecoveryConfirmed)}
	for _, current := range rootList {
		view.Pages = append(view.Pages, a.rootPage(current))
	}
	// Account zero stays first on every page; the remaining seven slots
	// follow the selected account's batch.
	start := 1
	if position > 0 {
		start += (position - 1) / 7 * 7
	}
	end := min(start+7, len(indexes))
	visible := append([]uint32{indexes[0]}, indexes[start:end]...)
	for _, index := range visible {
		page := a.groupPage(index)
		if start > 1 {
			previous := max(0, start-7)
			if previous == 1 {
				previous = 0
			}
			page.Nodes = append(page.Nodes, a.button("prevGroupPage/"+rootKey(indexes[previous]), "Previous accounts", false))
		}
		if end < len(indexes) {
			page.Nodes = append(page.Nodes, a.button("nextGroupPage/"+rootKey(indexes[end]), "Next accounts", false))
		}
		view.Pages = append(view.Pages, page)
	}
}

func (a *App) walletRootEvent(kind, id string) bool {
	if kind != "addWalletAccount" && kind != "recoverWalletAccounts" {
		return false
	}
	value, err := strconv.ParseUint(id, 10, 32)
	root := uint32(value)
	if err != nil || rootKey(root) != id || !a.rootExists(root) || a.closed || a.state.Locked || !a.state.RecoveryConfirmed || a.busy {
		return true
	}
	if kind == "addWalletAccount" {
		a.mutation("addWalletAccount", map[string]uint32{"rootId": root})
		return true
	}
	start, end, valid := recoveryRange(a.fields["recoverFrom/"+id], a.fields["recoverCount/"+id])
	if !valid {
		a.reportError("Recover deterministic accounts", ipc.NewRequestError("ACCOUNT_RECOVERY_INVALID_RANGE"))
		return true
	}
	a.mutation("discoverWalletAccounts", map[string]uint32{"rootId": root, "start": start, "end": end})
	return true
}
