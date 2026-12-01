package walletsigner

import (
	"encoding/json"
	"localwallet/internal/intents"
	"localwallet/internal/model"
	"localwallet/internal/signer"
	"localwallet/internal/strictjson"
)

func handleIntents(e *signer.Engine, method string, raw json.RawMessage) (json.RawMessage, error) {
	var out any
	var err error
	switch method {
	case "intentsSaved":
		var in struct {
			Cursor strictjson.Text `json:"cursor,omitempty"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			out, err = e.IntentsPage(string(in.Cursor))
		}
	case "intentsPrepare":
		var in struct {
			Plan    model.Plan      `json:"plan"`
			Binding intents.Binding `json:"binding"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.PrepareIntents(in.Plan, in.Binding)
		}
	case "intentsObserve":
		var in struct {
			ID           strictjson.Text `json:"id"`
			State        strictjson.Text `json:"state"`
			Provider     strictjson.Text `json:"provider"`
			DeliveryHash strictjson.Text `json:"deliveryHash"`
			RefundHash   strictjson.Text `json:"refundHash"`
			Receipt      *model.Receipt  `json:"receipt,omitempty"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.ObserveIntents(string(in.ID), string(in.State), string(in.Provider), string(in.DeliveryHash), string(in.RefundHash), in.Receipt)
		}
	default:
		err = signer.ErrDenied
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}
