// Package utils mirrors api/admin/utils.
package utils

import "github.com/hitkey-io/medusago/packages/core/utils/src/dal"

// StripOrderTransferTokens mirrors stripOrderTransferTokens on a record with
// "actions": it returns a copy of the record whose actions do not carry the
// transfer token. The token lets a customer accept an order transfer, so it is
// only meant for the customer it is sent to, never for admin users.
func StripOrderTransferTokens(record *dal.Record) *dal.Record {
	if record == nil {
		return nil
	}
	out := without(record, "")
	switch actions := value(record, "actions").(type) {
	case []any:
		stripped := make([]any, len(actions))
		for i, a := range actions {
			stripped[i] = a
			if action, ok := a.(*dal.Record); ok {
				stripped[i] = stripAction(action)
			}
		}
		out.Set("actions", stripped)
	case []*dal.Record:
		stripped := make([]*dal.Record, len(actions))
		for i, a := range actions {
			stripped[i] = stripAction(a)
		}
		out.Set("actions", stripped)
	}
	return out
}

// stripAction does not look at the action's type: it may be left out through
// "fields", so it cannot tell transfers apart.
func stripAction(action *dal.Record) *dal.Record {
	details, _ := value(action, "details").(*dal.Record)
	if details == nil || !details.Has("token") {
		return action
	}
	out := without(action, "")
	out.Set("details", without(details, "token"))
	return out
}

func value(r *dal.Record, key string) any {
	if r == nil {
		return nil
	}
	v, _ := r.Get(key)
	return v
}

// without returns a shallow copy of r without key.
func without(r *dal.Record, key string) *dal.Record {
	out := dal.NewRecord()
	for _, k := range r.Keys() {
		if k == key && key != "" {
			continue
		}
		v, _ := r.Get(k)
		out.Set(k, v)
	}
	return out
}
