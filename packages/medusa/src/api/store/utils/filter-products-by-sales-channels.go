package utils

import (
	medusahttp "github.com/hitkey-io/medusago/packages/core/framework/src/http"
	httputils "github.com/hitkey-io/medusago/packages/core/framework/src/http/utils"
	"github.com/hitkey-io/medusago/packages/core/query/src/joiner"
	"github.com/hitkey-io/medusago/packages/core/query/src/query"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
)

const productsRelation = "products"

func collectProductHolders(data any, holders *[]*dal.Record) {
	switch t := data.(type) {
	case []any:
		for _, item := range t {
			collectProductHolders(item, holders)
		}
	case []*dal.Record:
		for _, item := range t {
			collectProductHolders(item, holders)
		}
	case *dal.Record:
		if t == nil {
			return
		}
		for _, k := range t.Keys() {
			v, _ := t.Get(k)
			if k == productsRelation {
				switch v.(type) {
				case []any, []*dal.Record:
					*holders = append(*holders, t)
				}
			}
			collectProductHolders(v, holders)
		}
	}
}

func productRecords(holder *dal.Record) []*dal.Record {
	v, _ := holder.Get(productsRelation)
	switch t := v.(type) {
	case []*dal.Record:
		return t
	case []any:
		var out []*dal.Record
		for _, x := range t {
			if r, ok := x.(*dal.Record); ok && r != nil {
				out = append(out, r)
			}
		}
		return out
	}
	return nil
}

// FilterProductsBySalesChannels mirrors filterProductsBySalesChannels: it
// removes the expanded "products" of the given entities, at any depth, that
// are not in one of the publishable key's sales channels.
//
// /store/products filters on sales channels as route middleware, but sales
// channels are linked to products from another module, so store endpoints that
// expose products as a relation (product tags, product types, collections,
// categories) have to prune them after the query. Any new store route that
// resolves products through another entity has to call this too.
func FilterProductsBySalesChannels(req *medusahttp.MedusaRequest, data any) error {
	var holders []*dal.Record
	collectProductHolders(data, &holders)
	if len(holders) == 0 {
		return nil
	}
	var productIDs []any
	seen := map[any]bool{}
	for _, holder := range holders {
		for _, p := range productRecords(holder) {
			if id, _ := p.Get("id"); id != nil && id != "" && !seen[id] {
				seen[id] = true
				productIDs = append(productIDs, id)
			}
		}
	}
	var channelIDs []any
	if req.PublishableKeyContext != nil {
		v, _ := req.PublishableKeyContext.Get("sales_channel_ids")
		switch t := v.(type) {
		case []any:
			channelIDs = t
		case []string:
			for _, id := range t {
				channelIDs = append(channelIDs, id)
			}
		}
	}
	visible := map[any]bool{}
	if len(productIDs) > 0 && len(channelIDs) > 0 {
		channels := dal.NewRecord()
		channels.Set("id", channelIDs)
		f := dal.NewRecord()
		f.Set("id", productIDs)
		f.Set("sales_channels", channels)
		r, err := httputils.QueryOf(req.Scope).Graph(req.Ctx(), query.GraphInput{Entity: "product", Fields: []string{"id"}, Filters: f}, joiner.Options{})
		if err != nil {
			return err
		}
		for _, row := range r.Data {
			if p, ok := row.(*dal.Record); ok {
				id, _ := p.Get("id")
				visible[id] = true
			}
		}
	}
	for _, holder := range holders {
		kept := []any{}
		for _, p := range productRecords(holder) {
			if id, _ := p.Get("id"); visible[id] {
				kept = append(kept, p)
			}
		}
		holder.Set(productsRelation, kept)
	}
	return nil
}
