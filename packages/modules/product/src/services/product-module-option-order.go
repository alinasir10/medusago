package services

import (
	"context"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"fmt"

	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	utilsmodulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
)

// This file holds the option order (rank) methods of ProductModuleService and
// ProductRepository.

// hasOptionRelations mirrors hasOptionRelations: whether the relations to load
// on a product include its options or the option values of its variants, which
// are returned in the product's option order.
func hasOptionRelations(relations []string) bool {
	for _, r := range relations {
		for _, o := range []string{"options", "variants.options"} {
			if r == o || strings.HasPrefix(r, o+".") {
				return true
			}
		}
	}
	return false
}

// productOptionOrder mirrors ProductOptionOrder: the position of a product's
// linked options and option values, keyed by option id and option value id.
type productOptionOrder struct {
	options map[string]int
	values  map[string]int
}

// getOptionOrderByProductIDs mirrors
// ProductRepository.getOptionOrderByProductIds: options are ordered by the
// rank of their link to the product, and values by their own rank (unranked
// values last). Ties fall back to creation order. Only values linked to the
// product are part of the result.
func (s *ProductModuleService) getOptionOrderByProductIDs(ctx context.Context, productIDs []any) (map[string]*productOptionOrder, error) {
	out := map[string]*productOptionOrder{}
	if len(productIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `select "ppo"."product_id", "ppo"."product_option_id", "ppov"."product_option_value_id" from "product_product_option" as "ppo" left join "product_product_option_value" as "ppov" on "ppov"."product_product_option_id" = "ppo"."id" and "ppov"."deleted_at" is null left join "product_option_value" as "pov" on "pov"."id" = "ppov"."product_option_value_id" where "ppo"."product_id" = any($1) and "ppo"."deleted_at" is null order by ppo.rank asc, ppo.created_at asc, ppo.id asc, pov.rank asc nulls last, pov.created_at asc, pov.id asc`, toStrings(productIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for position := 0; rows.Next(); position++ {
		var productID, optionID string
		var valueID *string
		if err := rows.Scan(&productID, &optionID, &valueID); err != nil {
			return nil, err
		}
		order := out[productID]
		if order == nil {
			order = &productOptionOrder{options: map[string]int{}, values: map[string]int{}}
			out[productID] = order
		}
		if _, ok := order.options[optionID]; !ok {
			order.options[optionID] = position
		}
		if valueID != nil && *valueID != "" {
			order.values[*valueID] = position
		}
	}
	return out, rows.Err()
}

func positionOf(positions map[string]int, id string) int {
	if p, ok := positions[id]; ok && id != "" {
		return p
	}
	return math.MaxInt
}

func variantsWithOptions(product *dal.Record) []*dal.Record {
	vs, _ := product.Get("variants")
	var out []*dal.Record
	for _, v := range records(vs) {
		opts, _ := v.Get("options")
		if len(records(opts)) > 0 {
			out = append(out, v)
		}
	}
	return out
}

// filterAndSortOptions mirrors filterAndSortOptions: it orders each product's
// options by the rank of their link to the product, and narrows each option's
// values to the ones the product links, ordered by their rank. The option
// values of the product's variants follow the order of the product's options.
func (s *ProductModuleService) filterAndSortOptions(ctx context.Context, products []*dal.Record) error {
	var with []*dal.Record
	var ids []any
	for _, p := range products {
		id := str(p, "id")
		if id == "" {
			continue
		}
		opts, _ := p.Get("options")
		if len(records(opts)) == 0 && len(variantsWithOptions(p)) == 0 {
			continue
		}
		with = append(with, p)
		ids = append(ids, id)
	}
	if len(with) == 0 {
		return nil
	}
	orders, err := s.getOptionOrderByProductIDs(ctx, ids)
	if err != nil {
		return err
	}
	for _, p := range with {
		order := orders[str(p, "id")]
		if order == nil {
			order = &productOptionOrder{}
		}
		if opts, _ := p.Get("options"); opts != nil {
			options := slices.Clone(records(opts))
			sort.SliceStable(options, func(i, j int) bool {
				return positionOf(order.options, str(options[i], "id")) < positionOf(order.options, str(options[j], "id"))
			})
			for _, o := range options {
				vals, _ := o.Get("values")
				if vals == nil {
					continue
				}
				kept := []*dal.Record{}
				for _, v := range records(vals) {
					if _, ok := order.values[str(v, "id")]; ok {
						kept = append(kept, v)
					}
				}
				sort.SliceStable(kept, func(i, j int) bool {
					return positionOf(order.values, str(kept[i], "id")) < positionOf(order.values, str(kept[j], "id"))
				})
				o.Set("values", kept)
			}
			if options == nil {
				options = []*dal.Record{}
			}
			p.Set("options", options)
		}
		for _, v := range variantsWithOptions(p) {
			opts, _ := v.Get("options")
			values := slices.Clone(records(opts))
			optionID := func(value *dal.Record) string {
				if id := str(value, "option_id"); id != "" {
					return id
				}
				o, _ := value.Get("option")
				if r, ok := o.(*dal.Record); ok && r != nil {
					return str(r, "id")
				}
				return ""
			}
			sort.SliceStable(values, func(i, j int) bool {
				return positionOf(order.options, optionID(values[i])) < positionOf(order.options, optionID(values[j]))
			})
			v.Set("options", values)
		}
	}
	return nil
}

// nextOptionRanks returns the rank after the last option of each product
// (0 for a product without options).
func (s *ProductModuleService) nextOptionRanks(ctx context.Context, productIDs []string) (map[string]int, error) {
	rows, err := dal.QueryRows(ctx, s.db, `select "product_id", max("rank") as "max_rank" from "product_product_option" where "product_id" = any($1) and "deleted_at" is null group by "product_id"`, productIDs)
	if err != nil {
		return nil, dal.MapDBError(err)
	}
	out := map[string]int{}
	for _, r := range rows {
		n, _ := strconv.Atoi(fmt.Sprint(r["max_rank"]))
		out[fmt.Sprint(r["product_id"])] = n + 1
	}
	return out, nil
}

// validateOptionValuesCanBeRankedOnProduct mirrors
// validateOptionValuesCanBeRankedOnProduct_: the values of a global option are
// shared by every product linking the option, so they are only ranked by
// updating the option itself.
func (s *ProductModuleService) validateOptionValuesCanBeRankedOnProduct(ctx context.Context, updates []ProductOptionProductValueUpdate) error {
	var ids []any
	for _, u := range updates {
		if u.Ranks != nil && !slices.Contains(ids, any(u.ProductOptionID)) {
			ids = append(ids, u.ProductOptionID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	f := dal.NewRecord()
	f.Set("id", ids)
	options, err := s.Internal("ProductOption").List(ctx, f, utilsmodulessdk.FindConfig{})
	if err != nil {
		return err
	}
	var global []string
	for _, o := range options {
		if exclusive, _ := o.Get("is_exclusive"); exclusive != true {
			global = append(global, str(o, "id"))
		}
	}
	if len(global) > 0 {
		return common.NewMedusaError(common.MedusaErrorTypes.NOT_ALLOWED,
			fmt.Sprintf("The values of global product options can only be ranked by updating the option itself: [%s]", strings.Join(global, ", ")))
	}
	return nil
}

// rankOptionValues mirrors rankOptionValues_: it applies the ranks of the
// given updates to the values of their option.
func (s *ProductModuleService) rankOptionValues(ctx context.Context, updates []ProductOptionProductValueUpdate) error {
	var optionIDs []any
	for _, u := range updates {
		if u.Ranks != nil {
			optionIDs = append(optionIDs, u.ProductOptionID)
		}
	}
	if len(optionIDs) == 0 {
		return nil
	}
	f := dal.NewRecord()
	f.Set("option_id", optionIDs)
	values, err := s.Internal("ProductOptionValue").List(ctx, f, utilsmodulessdk.FindConfig{})
	if err != nil {
		return err
	}
	idByOptionAndValue := map[string]string{}
	for _, v := range values {
		idByOptionAndValue[str(v, "option_id")+"_"+str(v, "value")] = str(v, "id")
	}
	var ranked []any
	for _, u := range updates {
		if u.Ranks == nil {
			continue
		}
		for _, value := range u.Ranks.Keys() {
			id := idByOptionAndValue[u.ProductOptionID+"_"+value]
			if id == "" {
				return invalid(`Value "%s" is assigned a rank but is not defined in the list of values.`, value)
			}
			rank, _ := u.Ranks.Get(value)
			r := dal.NewRecord()
			r.Set("id", id)
			r.Set("rank", rank)
			ranked = append(ranked, r)
		}
	}
	if len(ranked) == 0 {
		return nil
	}
	_, err = s.Internal("ProductOptionValue").Update(ctx, ranked)
	return err
}

// rankProductOptions mirrors rankProductOptions_: it ranks each product's
// options in the order of the given option ids. Options of the product that
// are not in the list are left as they are.
func (s *ProductModuleService) rankProductOptions(ctx context.Context, optionIDsByProduct map[string][]string) error {
	if len(optionIDsByProduct) == 0 {
		return nil
	}
	var productIDs []any
	for id := range optionIDsByProduct {
		productIDs = append(productIDs, id)
	}
	f := dal.NewRecord()
	f.Set("product_id", productIDs)
	links, err := s.Internal("ProductProductOption").List(ctx, f, utilsmodulessdk.FindConfig{Select: []string{"id", "product_id", "product_option_id", "rank"}})
	if err != nil {
		return err
	}
	var ranked []any
	for _, l := range links {
		rank := slices.Index(optionIDsByProduct[str(l, "product_id")], str(l, "product_option_id"))
		current, _ := l.Get("rank")
		if rank == -1 || fmt.Sprint(current) == strconv.Itoa(rank) {
			continue
		}
		r := dal.NewRecord()
		r.Set("id", str(l, "id"))
		r.Set("rank", rank)
		ranked = append(ranked, r)
	}
	if len(ranked) == 0 {
		return nil
	}
	_, err = s.Internal("ProductProductOption").Update(ctx, ranked)
	return err
}
