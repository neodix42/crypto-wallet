package nativewallet

import (
	"encoding/json"
	"errors"
	"localwallet/internal/model"
	"localwallet/internal/webui"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func addRootAccount(a *App, base model.Account, root, index uint32) model.Account {
	base.ID = "public-account/" + rootKey(root) + "/" + rootKey(index)
	base.Index = index
	if root != 0 {
		base = model.WithImportedGroup(base, root)
	}
	a.state.Accounts = append(a.state.Accounts, base)
	return base
}

func TestWalletRootsSeparateTopTabsFromDeterministicAndNetworkPages(t *testing.T) {
	a, _, _ := fixture(t)
	base := ethAccount(t, a)
	addRootAccount(a, base, 0, 1)
	first := addRootAccount(a, base, model.ImportedGroupStart, 0)
	addRootAccount(a, base, model.ImportedGroupStart, 1)
	selected := addRootAccount(a, base, model.ImportedGroupStart, 2)
	addRootAccount(a, base, model.ImportedGroupStart+1, 0)
	a.tabs = []string{base.ID, first.ID, selected.ID}
	a.active = "wallet/" + selected.ID
	view := a.view()
	var roots, accounts []string
	for _, page := range view.Pages {
		if strings.HasPrefix(page.ID, "root/") {
			roots = append(roots, page.Title)
		}
		if strings.HasPrefix(page.ID, "group/") {
			accounts = append(accounts, page.Title)
			if page.ParentID != "root/2147483648" {
				t.Fatal("account crossed its seed root", page)
			}
		}
		if page.ID == a.active && page.ParentID != "group/"+rootKey(selected.GroupIndex()) {
			t.Fatal("network wallet lost deterministic account parent", page)
		}
		if _, found := findNode(page.Nodes, "importWallet"); found {
			t.Fatal("Import remained on a root/account/network page")
		}
	}
	if !reflect.DeepEqual(roots, []string{"Main wallet", "Imported 1", "Imported 2"}) || !reflect.DeepEqual(accounts, []string{"Account 0", "Account 1", "Account 2"}) {
		t.Fatal("wallet hierarchy or account-zero ordering incorrect", roots, accounts)
	}
	if view.AccountGroupID != "group/"+rootKey(selected.GroupIndex()) {
		t.Fatal("selected imported deterministic account lost", view.AccountGroupID)
	}
	a.event(webui.Event{ID: "tab", Value: "root/0"})
	if a.view().AccountGroupID != "group/0" {
		t.Fatal("switching roots kept another root's deterministic account")
	}
	a.event(webui.Event{ID: "tab", Value: "root/2147483648"})
	if a.view().AccountGroupID != view.AccountGroupID {
		t.Fatal("root did not remember its selected account")
	}
	if _, found := findNode(a.settingsPage(), "discoverAccounts"); found {
		t.Fatal("account recovery remained in Settings")
	}
}

func TestAccountZeroStaysFirstWhenPagingEachWalletRoot(t *testing.T) {
	for _, root := range []uint32{0, model.ImportedGroupStart} {
		t.Run(rootKey(root), func(t *testing.T) {
			a, _, _ := fixture(t)
			base := ethAccount(t, a)
			for index := uint32(0); index < 23; index++ {
				if root != 0 || index != 0 {
					addRootAccount(a, base, root, index)
				}
			}
			a.selectAccountGroup(model.AccountGroupIndex(root, 20))
			assertPage := func(want []uint32, previous, next string) {
				t.Helper()
				view := a.view()
				var got []uint32
				for _, page := range view.Pages {
					if !strings.HasPrefix(page.ID, "group/") {
						continue
					}
					_, index, valid := model.ParseAccountGroup(mustGroupIndex(t, page.ID))
					if !valid || page.ParentID != rootPageID(root) {
						t.Fatal("paged account lost its root", page)
					}
					got = append(got, index)
					for _, action := range []string{previous, next} {
						if action != "" {
							if _, found := findNode(page.Nodes, action); !found {
								t.Fatal("missing page navigation", page.ID, action)
							}
						}
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatal("Account 0 was not pinned before bounded account batch", got, want)
				}
			}
			previous := "prevGroupPage/" + rootKey(model.AccountGroupIndex(root, 8))
			next := "nextGroupPage/" + rootKey(model.AccountGroupIndex(root, 22))
			assertPage([]uint32{0, 15, 16, 17, 18, 19, 20, 21}, previous, next)
			a.event(webui.Event{ID: next})
			assertPage([]uint32{0, 22}, "prevGroupPage/"+rootKey(model.AccountGroupIndex(root, 15)), "")
			a.event(webui.Event{ID: previous})
			assertPage([]uint32{0, 8, 9, 10, 11, 12, 13, 14}, "prevGroupPage/"+rootKey(model.AccountGroupIndex(root, 0)), "nextGroupPage/"+rootKey(model.AccountGroupIndex(root, 15)))
			a.event(webui.Event{ID: "prevGroupPage/" + rootKey(model.AccountGroupIndex(root, 0))})
			assertPage([]uint32{0, 1, 2, 3, 4, 5, 6, 7}, "", "nextGroupPage/"+rootKey(model.AccountGroupIndex(root, 8)))
		})
	}
}

func mustGroupIndex(t *testing.T, pageID string) uint32 {
	t.Helper()
	value, err := strconv.ParseUint(strings.TrimPrefix(pageID, "group/"), 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	return uint32(value)
}

func TestRecoveryAndAddRequestsAreScopedToTheirWalletRoot(t *testing.T) {
	for _, root := range []uint32{0, model.ImportedGroupStart} {
		for _, action := range []string{"recoverWalletAccounts", "addWalletAccount"} {
			t.Run(rootKey(root)+"/"+action, func(t *testing.T) {
				a, ui, core := fixture(t)
				if root != 0 {
					addRootAccount(a, ethAccount(t, a), root, 0)
				}
				a.active = rootPageID(root)
				a.fields["recoverFrom/"+rootKey(root)] = "2"
				a.fields["recoverCount/"+rootKey(root)] = "3"
				state := a.state
				state.TotalAccounts = len(state.Accounts)
				calls := 0
				core.handler = func(_ uint64, method string, body, out any) error {
					switch method {
					case "accounts":
						return answer(out, state)
					case "networks":
						return answer(out, a.networks)
					}
					calls++
					expected := map[string]uint32{"rootId": root}
					wantMethod := "addWalletAccount"
					if action == "recoverWalletAccounts" {
						wantMethod = "discoverWalletAccounts"
						expected["start"], expected["end"] = 2, 4
					}
					if method != wantMethod || !reflect.DeepEqual(body, expected) {
						t.Errorf("request escaped selected root or range: %s %v", method, body)
					}
					return answer(out, struct{}{})
				}
				page := a.rootPage(root)
				if button, found := findNode(page.Nodes, action+"/"+rootKey(root)); !found || button.Disabled {
					t.Fatal("root management action missing", page)
				}
				a.event(webui.Event{ID: action + "/" + rootKey(root)})
				ui.apply(t)
				if calls != 1 {
					t.Fatal("root action issued extra mutation", calls)
				}
			})
		}
	}
}

func TestNewImportSelectsIndexZeroOfNewestRootAfterOlderDerivedAccounts(t *testing.T) {
	a, ui, core := fixture(t)
	base := ethAccount(t, a)
	addRootAccount(a, base, model.ImportedGroupStart, 0)
	addRootAccount(a, base, model.ImportedGroupStart, 19)
	addRootAccount(a, base, model.ImportedGroupStart+1, 0)
	state := a.state
	state.TotalAccounts = len(state.Accounts)
	core.handler = func(_ uint64, method string, _, out any) error {
		switch method {
		case "importWallet":
			return answer(out, struct{}{})
		case "accounts":
			return answer(out, state)
		case "networks":
			return answer(out, a.networks)
		}
		return errors.New("unexpected work")
	}
	a.event(webui.Event{ID: "importWallet"})
	ui.apply(t)
	if a.active != "group/2147483649" || a.fields["root"] != "2147483649" {
		t.Fatal("new import selected an older root's higher encoded account", a.active, a.fields["root"])
	}
}

func TestRootRecoveryPreservesClearedInputAndAuthoritativeIndices(t *testing.T) {
	a, _, _ := fixture(t)
	root := model.ImportedGroupStart
	addRootAccount(a, ethAccount(t, a), root, 0)
	a.state.NextAccountIndices = map[string]uint32{"0": 7, rootKey(root): 15}
	if next, ok := a.nextRootAccountIndex(root); !ok || next != 15 {
		t.Fatal("imported root ignored authoritative next index")
	}
	if next, ok := a.nextRootAccountIndex(0); !ok || next != 7 {
		t.Fatal("main root ignored authoritative next index")
	}
	a.fields["recoverFrom/"+rootKey(root)] = ""
	a.fields["recoverCount/"+rootKey(root)] = ""
	page := a.rootPage(root)
	from, _ := findNode(page.Nodes, "field/recoverFrom/"+rootKey(root))
	count, _ := findNode(page.Nodes, "field/recoverCount/"+rootKey(root))
	if from.Value != "" || count.Value != "" {
		t.Fatal("render silently replaced cleared recovery inputs")
	}
	before, _ := json.Marshal(a.state.Accounts)
	a.state.NextAccountIndices = map[string]uint32{"0": 7}
	if _, ok := a.nextRootAccountIndex(root); ok {
		t.Fatal("exhausted imported root invented a next index")
	}
	after, _ := json.Marshal(a.state.Accounts)
	if string(before) != string(after) {
		t.Fatal("navigation changed account identities")
	}
}

func TestExhaustedRootDoesNotInferNextIndexFromRemainingAccounts(t *testing.T) {
	a, _, _ := fixture(t)
	root := model.ImportedGroupStart
	addRootAccount(a, ethAccount(t, a), root, 0)
	// A current snapshot may omit the next-index map when every root is
	// exhausted, while archived high-index accounts are absent from the page.
	a.state.Revision = "authoritative-signer-revision"
	a.state.NextAccountIndices = nil
	a.state.NextAccountIndex = nil
	for _, current := range []uint32{0, root} {
		if _, available := a.nextRootAccountIndex(current); available {
			t.Fatal("inferred a reusable index from partial account descriptors", current)
		}
		button, found := findNode(a.rootPage(current).Nodes, "addWalletAccount/"+rootKey(current))
		if !found || !button.Disabled {
			t.Fatal("exhausted root enabled account creation", current, button)
		}
	}
}
