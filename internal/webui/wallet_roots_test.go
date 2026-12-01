package webui

import "testing"

func rootLayoutFixture() View {
	return View{Title: "CryptoWallet", Active: "group/2147483668", AccountGroupID: "group/2147483668", HeaderActions: []Node{{Kind: "button", ID: "importWallet", Text: "Import"}}, Pages: []Page{
		{ID: "root/0", Title: "Main wallet"},
		{ID: "root/2147483648", Title: "Imported 1"},
		{ID: "group/0", Title: "Account 0", ParentID: "root/0"},
		{ID: "group/2147483648", Title: "Account 0", ParentID: "root/2147483648"},
		{ID: "group/2147483668", Title: "Account 1", ParentID: "root/2147483648"},
		{ID: "wallet/imported-near-1", Title: "NEAR", ParentID: "group/2147483668"},
		{ID: "settings", Title: "Settings"},
	}}
}

func TestWalletRootAndAccountParentsRemainTypedAndBounded(t *testing.T) {
	v := rootLayoutFixture()
	if !validateView(v) {
		t.Fatal("valid wallet/account/network hierarchy rejected")
	}
	for _, mutate := range []func(*View){
		func(v *View) { v.Pages[0].ID = "root/01" },
		func(v *View) { v.Pages[0].ID = "root/1" },
		func(v *View) { v.Pages[1].ID = "root/2147483668" },
		func(v *View) { v.Pages[2].ParentID = "root/01" },
		func(v *View) { v.Pages[2].ParentID = "group/0" },
		func(v *View) { v.Pages[5].ParentID = "root/2147483648" },
		func(v *View) { v.Pages[0].ParentID = "root/0" },
		func(v *View) { v.HeaderActions[0].Kind = "entry" },
		func(v *View) { v.HeaderActions[0].Value = "secret payload" },
		func(v *View) { v.HeaderActions[0].Children = []Node{{Kind: "entry", ID: "field/phrase"}} },
		func(v *View) { v.HeaderActions = append(v.HeaderActions, v.HeaderActions[0]) },
	} {
		copy := cloneView(v)
		mutate(&copy)
		if validateView(copy) {
			t.Fatal("malformed root, parent or header action accepted")
		}
	}
	copy := cloneView(v)
	copy.HeaderActions[0].Text = "changed"
	if v.HeaderActions[0].Text != "Import" {
		t.Fatal("header actions shared mutable snapshots")
	}
}

func TestImportHeaderActionWorksAcrossWalletPagesWithoutBackgroundAuthority(t *testing.T) {
	v := rootLayoutFixture()
	for _, page := range v.Pages {
		v.Active = page.ID
		if !validEvent(v, Event{ID: "importWallet"}, false) || validEvent(v, Event{ID: "importWallet"}, true) || validEvent(v, Event{ID: "importWallet", Value: "phrase"}, false) {
			t.Fatal("header import did not retain exact enabled modal-free authority", page.ID)
		}
	}
	v.HeaderActions[0].Disabled = true
	if validEvent(v, Event{ID: "importWallet"}, false) {
		t.Fatal("disabled header import remained authorized")
	}
	v.HeaderActions = nil
	if validEvent(v, Event{ID: "importWallet"}, false) {
		t.Fatal("absent header import became a global method")
	}
	// Recovery belongs to its wallet's main page and does not gain the
	// header's global availability simply because it exists on another page.
	v.Pages[0].Nodes = []Node{{Kind: "button", ID: "recoverWalletAccounts/0"}}
	v.Active = "settings"
	if validEvent(v, Event{ID: "recoverWalletAccounts/0"}, false) {
		t.Fatal("inactive wallet recovery was authorized")
	}
	v.Active = "root/0"
	if !validEvent(v, Event{ID: "recoverWalletAccounts/0"}, false) {
		t.Fatal("active wallet main-page recovery was denied")
	}
}

func TestNearIntentsHeaderActionIsExactAndModalBound(t *testing.T) {
	v := rootLayoutFixture()
	v.HeaderActions = append(v.HeaderActions, Node{Kind: "button", ID: "nearIntents", Text: "Near intents"})
	v.Pages = append(v.Pages, Page{ID: "intents", Title: "Near intents"})
	if !validateView(v) {
		t.Fatal("dedicated intents page rejected")
	}
	for _, page := range v.Pages {
		v.Active = page.ID
		if !validEvent(v, Event{ID: "nearIntents"}, false) || validEvent(v, Event{ID: "nearIntents"}, true) || validEvent(v, Event{ID: "nearIntents", Value: "arbitrary request"}, false) {
			t.Fatal("header action lost exact foreground authority", page.ID)
		}
	}
	v.HeaderActions[1].Disabled = true
	if validEvent(v, Event{ID: "nearIntents"}, false) {
		t.Fatal("locked/recovery-disabled header remained authorized")
	}
	v.HeaderActions[1].Text = "Near Intents"
	if validateView(v) {
		t.Fatal("unique exact header label changed")
	}
}
