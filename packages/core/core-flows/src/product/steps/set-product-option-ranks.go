package steps

import (
	"fmt"
	"sort"
	"strings"

	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	utilsmodulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
	"github.com/hitkey-io/medusago/packages/core/utils/src/totals"
	"github.com/hitkey-io/medusago/packages/core/workflows-sdk/src/utils/composer"
)

// SetProductOptionRanksStepInput mirrors SetProductOptionRanksStepInput: Ranks
// is keyed by the options' titles; options left out keep their current
// position as their rank.
type SetProductOptionRanksStepInput struct {
	ProductID string      `json:"product_id"`
	Ranks     *dal.Record `json:"ranks"`
}

func optionIDsUpdate(ids []any) *dal.Record {
	u := dal.NewRecord()
	u.Set("option_ids", ids)
	return u
}

// SetProductOptionRanksStep mirrors setProductOptionRanksStep.
var SetProductOptionRanksStep = composer.CreateStep("set-product-option-ranks",
	func(ctx composer.StepExecutionContext, in SetProductOptionRanksStepInput) (composer.StepResponse[any], error) {
		svc := ProductService(ctx.Container)
		f := dal.NewRecord()
		f.Set("id", in.ProductID)
		products, err := svc.ListBySuffix(ctx.Context, "Products", f, utilsmodulessdk.FindConfig{Relations: []string{"options"}})
		if err != nil {
			return composer.StepResponse[any]{}, err
		}
		if len(products) == 0 {
			return composer.StepResponse[any]{}, common.NewMedusaError(common.MedusaErrorTypes.NOT_FOUND, fmt.Sprintf("Product with id: %s was not found", in.ProductID))
		}
		type rankedOption struct {
			id       any
			title    string
			position int
			rank     any
		}
		// the product's options are returned in their current order
		var options []rankedOption
		previous := []any{}
		byTitle := map[string]int{}
		raw, _ := products[0].Get("options")
		for i, o := range anyList(raw) {
			r, _ := o.(*dal.Record)
			if r == nil {
				continue
			}
			id, _ := r.Get("id")
			title, _ := r.Get("title")
			t, _ := title.(string)
			options = append(options, rankedOption{id: id, title: t, position: i, rank: i})
			previous = append(previous, id)
			byTitle[t]++
		}
		var unknown, ambiguous []string
		for _, t := range in.Ranks.Keys() {
			switch n := byTitle[t]; {
			case n == 0:
				unknown = append(unknown, t)
			case n > 1:
				ambiguous = append(ambiguous, t)
			}
		}
		if len(unknown) > 0 {
			return composer.StepResponse[any]{}, common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA,
				fmt.Sprintf("Cannot rank product options that aren't linked to the product: [%s]", strings.Join(unknown, ", ")))
		}
		if len(ambiguous) > 0 {
			return composer.StepResponse[any]{}, common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA,
				fmt.Sprintf("Cannot rank product options that share their title with another option of the product: [%s]", strings.Join(ambiguous, ", ")))
		}
		// unlisted options keep their position as rank; ties keep the current order
		for i := range options {
			if rank, _ := in.Ranks.Get(options[i].title); rank != nil {
				options[i].rank = rank
			}
		}
		sort.SliceStable(options, func(i, j int) bool { return totals.Lt(options[i].rank, options[j].rank) })
		order := make([]any, len(options))
		for i, o := range options {
			order[i] = o.id
		}
		if _, err := svc.UpdateProducts(ctx.Context, in.ProductID, optionIDsUpdate(order)); err != nil {
			return composer.StepResponse[any]{}, err
		}
		data := optionIDsUpdate(previous)
		data.Set("product_id", in.ProductID)
		return composer.NewStepResponse[any](nil, any(data)), nil
	},
	func(ctx composer.StepExecutionContext, data any) error {
		previous, _ := data.(*dal.Record)
		if previous == nil {
			return nil
		}
		id, _ := previous.Get("product_id")
		ids, _ := previous.Get("option_ids")
		_, err := ProductService(ctx.Container).UpdateProducts(ctx.Context, id, optionIDsUpdate(anyList(ids)))
		return err
	})
