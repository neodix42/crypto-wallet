package webui

import "testing"

func TestIntentsTrackingBridgeAcceptsOnlyCurrentEnabledPayloadFreeAction(t *testing.T) {
	v := View{Active: "intents", Pages: []Page{{ID: "intents", Title: "Near intents", Nodes: []Node{{Kind: "button", ID: "intentsStopTracking", Text: "Stop tracking"}, {Kind: "button", ID: "intentsStatus", Text: "Check original swap status"}}}}}
	if !validEvent(v, Event{ID: "intentsStopTracking"}, false) {
		t.Fatal("current Stop tracking was rejected")
	}
	for _, e := range []Event{{ID: "intentsStopTracking", Value: "foreign-flow"}, {ID: "intentsStopTracking/foreign"}, {ID: "intentsStopTracking", Value: `{"keepUnlocked":true}`}} {
		if validEvent(v, e, false) {
			t.Fatal("tracking action accepted mutable identity or keep-auth flag", e.ID)
		}
	}
	if validEvent(v, Event{ID: "intentsStopTracking"}, true) {
		t.Fatal("tracking action crossed native approval")
	}
	v.Pages[0].Nodes[0].Disabled = true
	if validEvent(v, Event{ID: "intentsStopTracking"}, false) {
		t.Fatal("acknowledged/stopped action remained authorized")
	}
	v.Pages[0].Nodes = nil
	if validEvent(v, Event{ID: "intentsStopTracking"}, false) {
		t.Fatal("stale tracking action survived current flow removal")
	}
}
