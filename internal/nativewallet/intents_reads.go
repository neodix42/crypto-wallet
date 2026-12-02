package nativewallet

import (
	"context"
	"strconv"
	"time"

	"localwallet/internal/ipc"
)

type intentsReadBackend interface {
	CallIntentsReadAt(context.Context, uint64, string, any, any) error
}

func (a *App) callIntentsRead(ctx context.Context, generation uint64, method string, body, out any) error {
	if reader, ok := a.core.(intentsReadBackend); ok {
		return reader.CallIntentsReadAt(ctx, generation, method, body, out)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.callAt(generation, method, body, out)
}
func (a *App) purgeIntentsReadMetadata() {
	if a.closed || a.intents == nil {
		return
	}
	r := a.intents
	now := time.Now()
	changed := false
	if r.result != nil && r.result.State == "PREVIEW" && r.result.ExpiresAt <= now.Add(-23*time.Hour).Unix() {
		a.stopIntentsReads()
		r.result = nil
		r.uncertain = false
		r.reason = ""
		delete(r.readReasons, "quote")
		delete(r.readReasons, "status")
		r.revision++
		changed = true
	}
	assetsExpired := r.assetsObservedAt > 0 && r.assetsObservedAt <= now.Add(-23*time.Hour).Unix() || r.assetsObservedAt == 0 && !r.assetsChecked.IsZero() && now.Sub(r.assetsChecked) >= 23*time.Hour
	if assetsExpired {
		a.stopIntentsReads()
		r.assets = nil
		r.assetsObservedAt = 0
		r.assetsChecked = time.Time{}
		delete(r.readReasons, "assets")
		r.revision++
		changed = true
	}
	if changed {
		a.render()
	}
}
func (a *App) nextIntentsRead() {
	a.purgeIntentsReadMetadata()
	if a.closed || a.intents == nil && a.active != "intents" {
		return
	}
	r := a.intentsData()
	if r.loading || a.closed || a.busy || a.background || len(a.errorQueue) > 0 || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "intents" {
		return
	}
	if r.assetsChecked.IsZero() {
		a.startIntentsRead("assets", false)
		return
	}
	if r.savedChecked.IsZero() {
		a.startIntentsRead("list", false)
		return
	}
	sourceFinalizing := r.result != nil && intentsSourceNeedsFinality(*r.result)
	if r.trackingStopped != "" && r.result != nil && r.trackingStopped == r.result.ID {
		return
	}
	if r.result != nil && r.result.State != "PREVIEW" && (!intentsTerminal(r.result.State) || sourceFinalizing) && time.Since(r.statusChecked) >= 10*time.Second {
		a.startIntentsRead("status", false)
	}
}
func (a *App) startIntentsRead(kind string, user bool) {
	if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "intents" {
		return
	}
	r := a.intentsData()
	if r.loading {
		return
	}
	var request any = struct{}{}
	method := ""
	switch kind {
	case "assets":
		method = "intentsAssets"
	case "list":
		r.nextCursor = ""
		method = "intentsList"
	case "listMore":
		if _, ok := intentsCursor(r.nextCursor); !ok {
			return
		}
		request = map[string]string{"cursor": r.nextCursor}
		method = "intentsList"
	case "quote":
		if r.uncertain || r.result != nil && r.result.State != "PREVIEW" {
			return
		}
		q, ok := a.intentsRequest()
		if !ok {
			return
		}
		request = q
		method = "intentsQuote"
	case "status":
		if user {
			r.trackingStopped = ""
			if r.result != nil {
				a.trackIntentsIdle(r, *r.result)
			}
		}
		if r.result == nil || r.result.State == "PREVIEW" && !r.uncertain {
			return
		}
		request = map[string]string{"id": r.result.ID}
		method = "intentsStatus"
	case "open":
		if user {
			r.trackingStopped = ""
		}
		if r.openingWorkflow == "" || r.openingOperation == nil {
			return
		}
		request = map[string]string{"id": r.openingWorkflow}
		method = "intentsStatus"
	default:
		return
	}
	r.loading = true
	if !r.uncertain {
		r.reason = ""
	}
	r.serial++
	serial, revision, epoch, generation := r.serial, r.revision, a.epoch, a.core.Generation()
	resultID := ""
	if r.result != nil {
		resultID = r.result.ID
	}
	openingWorkflow := r.openingWorkflow
	openingOperation := r.openingOperation
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	r.cancel = cancel
	a.render()
	go func() {
		var catalogue intentsAssetsResult
		var flow intentsFlow
		var list struct {
			Swaps      []intentsFlow `json:"swaps"`
			NextCursor string        `json:"nextCursor"`
		}
		var out any = &flow
		if kind == "assets" {
			out = &catalogue
		} else if kind == "list" || kind == "listMore" {
			out = &list
		}
		err := a.callIntentsRead(ctx, generation, method, request, out)
		a.ui.Dispatch(func() {
			defer cancel()
			if a.intents != r || r.serial != serial {
				return
			}
			r.loading = false
			r.cancel = nil
			if a.closed || a.epoch != epoch || r.revision != revision || a.active != "intents" || a.state.Locked || a.busy {
				return
			}
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			switch kind {
			case "open":
				r.statusChecked = time.Now()
				if err == nil && (!a.validIntentsFlow(flow) || flow.ID != openingWorkflow || flow.State == "PREVIEW" || openingOperation == nil || !a.intentsFlowMatchesOperation(flow, *openingOperation)) {
					err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
				}
				if err == nil && !a.rememberIntentsFlow(r, flow) {
					err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
				}
				if err == nil {
					r.idleUncertain = false
					r.result = &flow
					r.pending = nil
					r.uncertain = false
					r.reason = ""
					r.openingWorkflow = ""
					r.openingOperation = nil
					a.fields["intentsSourceAccount"], a.fields["intentsSourceAsset"], a.fields["intentsTargetAccount"], a.fields["intentsTargetAsset"], a.fields["intentsAmount"], a.fields["intentsSlippage"] = flow.SourceAccountID, flow.SourceAssetID, flow.TargetAccountID, flow.TargetAssetID, flow.Amount, flow.Slippage
				}
			case "assets":
				r.assetsChecked = time.Now()
				if err == nil && !a.validIntentsAssets(catalogue) {
					err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
				}
				if err == nil {
					r.assets = catalogue.Assets
					r.assetsObservedAt = catalogue.ObservedAt
				}
			case "list", "listMore":
				r.savedChecked = time.Now()
				seen := map[string]bool{}
				compatible := []intentsFlow{}
				unavailable := 0
				offset := 0
				newerChecked := map[string]intentsFlow{}
				priorBindings := map[string]intentsFlow{}
				for _, saved := range r.saved {
					priorBindings[saved.ID] = saved
				}
				if kind == "listMore" {
					compatible = append(compatible, r.saved...)
					unavailable = r.unavailable
					for id := range r.savedIDs {
						seen[id] = true
					}
					offset, _ = intentsCursor(request.(map[string]string)["cursor"])
				}
				if err == nil && (len(list.Swaps) > 100 || len(seen)+len(list.Swaps) > 1000) {
					err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
				}
				if err == nil && list.NextCursor != "" {
					next, ok := intentsCursor(list.NextCursor)
					if !ok || len(list.Swaps) == 0 || next != offset+len(list.Swaps) {
						err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
					}
				}
				if err == nil {
					for _, saved := range list.Swaps {
						if seen[saved.ID] || saved.State == "PREVIEW" || !a.validIntentsFlow(saved) && !a.unavailableIntentsFlow(saved) {
							err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
							break
						}
						seen[saved.ID] = true
						if prior, ok := priorBindings[saved.ID]; ok && !intentsObservationBinding(prior, saved) {
							err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
							break
						}
						if checked, ok := r.checkedFlows[saved.ID]; ok {
							if !intentsObservationBinding(saved, checked) {
								err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
								break
							}
							if !newerIntentsListObservation(saved, checked) {
								saved = copyIntentsFlow(checked)
							} else {
								newerChecked[saved.ID] = copyIntentsFlow(saved)
							}
						}
						if a.unavailableIntentsFlow(saved) {
							unavailable++
						} else {
							compatible = append(compatible, saved)
						}
					}
				}
				if err == nil {
					for id, flow := range newerChecked {
						r.checkedFlows[id] = flow
					}
					r.saved = compatible
					r.unavailable = unavailable
					r.savedIDs = seen
					r.nextCursor = list.NextCursor
					if kind == "list" {
						delete(r.readReasons, "listMore")
					}
				}
			case "quote":
				q := request.(intentsQuoteRequest)
				if err == nil && (!a.validIntentsFlow(flow) || !q.matches(flow) || flow.State != "PREVIEW" || flow.ExpiresAt <= time.Now().Unix()) {
					err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
				}
				if err == nil {
					r.idleUncertain = false
					r.result = &flow
					r.pending = nil
					r.uncertain = false
					r.reason = ""
				}
			case "status":
				r.statusChecked = time.Now()
				if err == nil && (!a.validIntentsFlow(flow) || flow.ID != resultID || r.result == nil || !intentsSameBinding(*r.result, flow)) {
					err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
				}
				if err == nil && !a.rememberIntentsFlow(r, flow) {
					err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
				}
				if err == nil {
					r.idleUncertain = false
					r.result = &flow
					r.pending = nil
					r.uncertain = false
					r.reason = ""
				}
			}
			if r.readReasons == nil {
				r.readReasons = map[string]string{}
			}
			if err != nil {
				description := "status"
				switch kind {
				case "assets":
					description = "supported assets"
				case "quote":
					description = "quote"
				case "list", "listMore":
					description = "saved swaps"
				}
				r.readReasons[kind] = "Near intents could not read " + description + ". " + safeError(err)
				if user && kind == "quote" {
					a.reportError("Quote Near intents swap", err)
				}
			} else {
				delete(r.readReasons, kind)
			}
			a.render()
		})
	}()
}
func intentsSameBinding(a, b intentsFlow) bool {
	return (a.DepositOperationID == "" || a.DepositOperationID == b.DepositOperationID) && a.ID == b.ID && a.SourceAccountID == b.SourceAccountID && a.SourceAssetID == b.SourceAssetID && a.TargetAccountID == b.TargetAccountID && a.TargetAssetID == b.TargetAssetID && intentsNumericEqual(a.Amount, b.Amount, 36) && intentsNumericEqual(a.Slippage, b.Slippage, 2) && a.RecipientAddress == b.RecipientAddress && a.RefundAddress == b.RefundAddress
}

func intentsCursor(value string) (int, bool) {
	n, err := strconv.Atoi(value)
	return n, err == nil && n > 0 && n <= 1000 && strconv.Itoa(n) == value
}
