package steps

import (
	"fmt"
	"slices"

	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	utilsmodulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
	"github.com/hitkey-io/medusago/packages/core/workflows-sdk/src/utils/composer"
	"github.com/hitkey-io/medusago/packages/modules/product/src/services"
)

// UpdateProductsStepInput mirrors UpdateProductsStepInput: either
// Selector/Update or Products.
type UpdateProductsStepInput struct {
	Selector *dal.Record
	Update   *dal.Record
	Products []*dal.Record
	Batch    bool
}

// buildRestoreData mirrors buildRestoreData: only the fields the update sets
// are restored, so unrelated references loaded with the product (e.g. type
// next to type_id) don't override the restored values. Metadata is merged on
// update, so the keys the update added are cleared with "".
func buildRestoreData(product, update *dal.Record) *dal.Record {
	restore := dal.NewRecord()
	restore.Set("id", func() any { v, _ := product.Get("id"); return v }())
	options, _ := product.Get("options")
	restore.Set("options", options)
	if update != nil {
		for _, key := range update.Keys() {
			if key == "options" || !product.Has(key) {
				continue
			}
			v, _ := product.Get(key)
			restore.Set(key, v)
		}
	}
	metadata, _ := restore.Get("metadata")
	current, isRec := metadata.(*dal.Record)
	var updateMetadata *dal.Record
	if update != nil {
		updateMetadata, _ = func() any { v, _ := update.Get("metadata"); return v }().(*dal.Record)
	}
	if isRec && current != nil && current.Len() > 0 && updateMetadata != nil {
		merged := dal.NewRecord()
		for _, k := range current.Keys() {
			v, _ := current.Get(k)
			merged.Set(k, v)
		}
		for _, k := range updateMetadata.Keys() {
			if !merged.Has(k) {
				merged.Set(k, "")
			}
		}
		restore.Set("metadata", merged)
	}
	return restore
}

// updateProductsCompensation is the compensation data of updateProductsStep.
func updateProductsCompensation(prev []*dal.Record, targetOptionIDs *dal.Record) *dal.Record {
	data := dal.NewRecord()
	list := make([]any, len(prev))
	for i, p := range prev {
		list[i] = p
	}
	data.Set("prevProducts", list)
	data.Set("targetOptionIdsByProductId", targetOptionIDs)
	return data
}

// UpdateProductsStep mirrors updateProductsStep. The compensation reverts
// the scalar fields with upsertProducts, then the option links and their
// order.
var UpdateProductsStep = composer.CreateStep("update-products",
	func(ctx composer.StepExecutionContext, in UpdateProductsStepInput) (composer.StepResponse[[]*dal.Record], error) {
		svc := ProductService(ctx.Container)
		targetOptionIDs := dal.NewRecord()
		if in.Batch {
			for _, p := range in.Products {
				if id, _ := p.Get("id"); id == nil || id == "" {
					return composer.StepResponse[[]*dal.Record]{}, common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA, "Product ID is required when doing a batch update of products")
				}
			}
			if len(in.Products) == 0 {
				return composer.NewStepResponse([]*dal.Record{}, any(updateProductsCompensation(nil, targetOptionIDs))), nil
			}
			idList := make([]any, len(in.Products))
			updateByID := map[any]*dal.Record{}
			for i, p := range in.Products {
				idList[i], _ = p.Get("id")
				// new Map(entries): the last entry of an id wins
				updateByID[idList[i]] = p
				if ids, ok := p.Get("option_ids"); ok {
					if s, isStr := idList[i].(string); isStr {
						targetOptionIDs.Set(s, ids)
					}
				}
			}
			f := dal.NewRecord()
			f.Set("id", idList)
			prev, err := svc.ListBySuffix(ctx.Context, "Products", f, utilsmodulessdk.FindConfig{Relations: []string{"options.values"}})
			if err != nil {
				return composer.StepResponse[[]*dal.Record]{}, err
			}
			products, err := svc.UpsertProducts(ctx.Context, in.Products)
			if err != nil {
				return composer.StepResponse[[]*dal.Record]{}, err
			}
			restore := make([]*dal.Record, len(prev))
			for i, p := range prev {
				id, _ := p.Get("id")
				restore[i] = buildRestoreData(p, updateByID[id])
			}
			return composer.NewStepResponse(products, any(updateProductsCompensation(restore, targetOptionIDs))), nil
		}
		var objs []common.ObjectLike
		if in.Update != nil {
			objs = []common.ObjectLike{in.Update}
		}
		selects, relations := common.GetSelectsAndRelationsFromObjectArray(objs, common.SelectsAndRelationsOptions{ObjectFields: []string{"metadata"}}, "")
		hasOV := false
		for _, r := range relations {
			if r == "options.values" {
				hasOV = true
			}
		}
		if !hasOV {
			relations = append(relations, "options.values")
		}
		prev, err := svc.ListBySuffix(ctx.Context, "Products", in.Selector, utilsmodulessdk.FindConfig{Select: selects, Relations: relations})
		if err != nil {
			return composer.StepResponse[[]*dal.Record]{}, err
		}
		if in.Update != nil {
			if ids, ok := in.Update.Get("option_ids"); ok {
				for _, p := range prev {
					id, _ := p.Get("id")
					if s, ok := id.(string); ok {
						targetOptionIDs.Set(s, ids)
					}
				}
			}
		}
		products, err := svc.UpdateProducts(ctx.Context, in.Selector, in.Update)
		if err != nil {
			return composer.StepResponse[[]*dal.Record]{}, err
		}
		restore := make([]*dal.Record, len(prev))
		for i, p := range prev {
			restore[i] = buildRestoreData(p, in.Update)
		}
		return composer.NewStepResponse(products, any(updateProductsCompensation(restore, targetOptionIDs))), nil
	},
	func(ctx composer.StepExecutionContext, data any) error {
		var prev []*dal.Record
		if r, ok := data.(*dal.Record); ok && r != nil {
			list, _ := r.Get("prevProducts")
			switch t := list.(type) {
			case []any:
				for _, x := range t {
					if p, ok := x.(*dal.Record); ok {
						prev = append(prev, p)
					}
				}
			case []*dal.Record:
				prev = t
			}
		}
		if len(prev) == 0 {
			return nil
		}
		rest := make([]*dal.Record, len(prev))
		for i, p := range prev {
			r := dal.NewRecord()
			for _, k := range p.Keys() {
				if k == "options" {
					continue
				}
				v, _ := p.Get(k)
				r.Set(k, v)
			}
			rest[i] = r
		}
		if _, err := ProductService(ctx.Container).UpsertProducts(ctx.Context, rest); err != nil {
			return err
		}
		targets, _ := recordValue(data, "targetOptionIdsByProductId").(*dal.Record)
		return restoreOptionLinks(ctx, prev, targets)
	})

func recordValue(v any, key string) any {
	r, _ := v.(*dal.Record)
	if r == nil {
		return nil
	}
	x, _ := r.Get(key)
	return x
}

// restoreOptionLinks reconciles the option links by diffing the prior
// associations against the option_ids the update targeted.
func restoreOptionLinks(ctx composer.StepExecutionContext, prev []*dal.Record, targets *dal.Record) error {
	if targets == nil || targets.Len() == 0 {
		return nil
	}
	svc := ProductService(ctx.Container)
	var unlink, relink []services.ProductOptionProductPair
	var relinkOptionIDs []any
	var priorOrders []*dal.Record
	for _, product := range prev {
		id := fmt.Sprint(recordValue(product, "id"))
		target := recordValue(targets, id)
		if target == nil {
			continue
		}
		targetIDs := map[string]bool{}
		for _, t := range anyList(target) {
			targetIDs[fmt.Sprint(t)] = true
		}
		priorIDs := map[string]bool{}
		order := []any{}
		for _, o := range anyList(recordValue(product, "options")) {
			optionID := fmt.Sprint(recordValue(o, "id"))
			priorIDs[optionID] = true
			order = append(order, optionID)
			if targetIDs[optionID] {
				continue
			}
			// options the update dropped are restored and linked again with
			// the exact values the product had
			values := []any{}
			for _, v := range anyList(recordValue(o, "values")) {
				values = append(values, recordValue(v, "id"))
			}
			relink = append(relink, services.ProductOptionProductPair{ProductID: id, ProductOptionID: optionID, ValueIDs: values, HasValueIDs: true})
			if !slices.Contains(relinkOptionIDs, any(optionID)) {
				relinkOptionIDs = append(relinkOptionIDs, optionID)
			}
		}
		// options the update added are unlinked
		for _, t := range anyList(target) {
			if optionID := fmt.Sprint(t); !priorIDs[optionID] {
				unlink = append(unlink, services.ProductOptionProductPair{ProductID: id, ProductOptionID: optionID})
			}
		}
		u := optionIDsUpdate(order)
		u.Set("id", id)
		priorOrders = append(priorOrders, u)
	}
	if len(unlink) > 0 {
		if _, err := svc.RemoveProductOptionFromProduct(ctx.Context, unlink); err != nil {
			return err
		}
	}
	if len(relink) > 0 {
		// restoring un-soft-deletes orphaned exclusive options; noop otherwise
		if _, err := svc.Internal("ProductOption").Restore(ctx.Context, relinkOptionIDs); err != nil {
			return err
		}
		if err := svc.AddProductOptionToProduct(ctx.Context, relink); err != nil {
			return err
		}
	}
	// The update ranked the options it kept, and options linked again are placed
	// last: put the products' options back in their prior order.
	if len(priorOrders) > 0 {
		if _, err := svc.UpsertProducts(ctx.Context, priorOrders); err != nil {
			return err
		}
	}
	return nil
}
