package signer

import (
	"bytes"
	"encoding/json"
	"time"

	"localwallet/internal/chains/near"
	"localwallet/internal/chains/ton"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

// A private one-use capability permits exactly one freshly reviewed Intents
// deposit in the current unlocked recovery-confirmed session. It is never a
// public flag, persisted grant, or authority for an ordinary wallet transfer.
type intentsSigningAuthorization struct {
	owner                        *vault.Data
	generation                   uint64
	id, workflow, digest         string
	binding, source, destination []byte
	expires                      int64
}

func (e *Engine) intentsAuthorizationOperation(cap *intentsSigningAuthorization, state string, generation uint64) (*journal.Operation, error) {
	if cap == nil || e.intentsSigningAuth != cap || !e.canAuthorize() || e.data != cap.owner || e.data.Generation != generation || e.Environment != "mainnet" || e.data.Environment != "mainnet" || cap.expires <= time.Now().Unix() {
		return nil, ErrDenied
	}
	record, _, err := e.intentsSigning(cap.id)
	if err != nil || record == nil || record.Binding.ID != cap.workflow {
		return nil, ErrDenied
	}
	binding, bindingErr := json.Marshal(record.Binding)
	source, sourceErr := e.account(record.Binding.Source.ID)
	target, targetErr := e.account(record.Binding.Target.ID)
	currentSource, sourceJSONErr := json.Marshal(source)
	currentTarget, targetJSONErr := json.Marshal(target)
	if bindingErr != nil || sourceErr != nil || targetErr != nil || sourceJSONErr != nil || targetJSONErr != nil || !bytes.Equal(binding, cap.binding) || !bytes.Equal(currentSource, cap.source) || !bytes.Equal(currentTarget, cap.destination) {
		return nil, ErrDenied
	}
	for i := range e.data.Operations {
		op := &e.data.Operations[i]
		if op.Plan.ID == cap.id {
			if op.State != state || op.Signed != nil || op.Digest != cap.digest || journal.Digest(op.Plan) != cap.digest || op.Plan.Expires != cap.expires {
				return nil, ErrDenied
			}
			return op, nil
		}
	}
	return nil, ErrDenied
}

// SignIntents is the private coordinator path. Its existing exact native
// economic review is the sole consent; the unlocked session supplies storage
// authentication. Durable signing state prevents replay, including after crash.
func (e *Engine) SignIntents(id string) (model.Signed, error) {
	if !e.canAuthorize() || e.intentsSigningAuth != nil {
		return model.Signed{}, ErrDenied
	}
	record, _, err := e.intentsSigning(id)
	if err != nil || record == nil {
		return model.Signed{}, ErrDenied
	}
	for _, op := range e.data.Operations {
		if op.Plan.ID != id {
			continue
		}
		if op.State != "PREPARED" || op.Signed != nil || near.IsStakingPlan(op.Plan) || near.IsTokenRegistrationPlan(op.Plan) || ton.IsDeploymentPlan(op.Plan) {
			return model.Signed{}, ErrDenied
		}
		binding, bindingErr := json.Marshal(record.Binding)
		source, sourceErr := e.account(record.Binding.Source.ID)
		target, targetErr := e.account(record.Binding.Target.ID)
		sourceRaw, sourceJSONErr := json.Marshal(source)
		targetRaw, targetJSONErr := json.Marshal(target)
		if bindingErr != nil || sourceErr != nil || targetErr != nil || sourceJSONErr != nil || targetJSONErr != nil {
			return model.Signed{}, ErrDenied
		}
		cap := &intentsSigningAuthorization{owner: e.data, generation: e.data.Generation, id: id, workflow: record.Binding.ID, digest: op.Digest, binding: binding, source: sourceRaw, destination: targetRaw, expires: op.Plan.Expires}
		e.intentsSigningAuth = cap
		defer func() {
			if e.intentsSigningAuth == cap {
				e.intentsSigningAuth = nil
			}
			clear(cap.binding)
			clear(cap.source)
			clear(cap.destination)
		}()
		if _, err := e.intentsAuthorizationOperation(cap, "PREPARED", cap.generation); err != nil {
			return model.Signed{}, err
		}
		return e.Sign(id)
	}
	return model.Signed{}, ErrDenied
}
