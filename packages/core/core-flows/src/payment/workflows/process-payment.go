package workflows

import (
	commonsteps "github.com/hitkey-io/medusago/packages/core/core-flows/src/common/steps"
	lockingsteps "github.com/hitkey-io/medusago/packages/core/core-flows/src/locking/steps"
	paymentsteps "github.com/hitkey-io/medusago/packages/core/core-flows/src/payment/steps"
	"github.com/hitkey-io/medusago/packages/core/query/src/query"
	paymenttypes "github.com/hitkey-io/medusago/packages/core/types/src/payment"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	"github.com/hitkey-io/medusago/packages/core/workflows-sdk/src/utils/composer"
)

// ProcessPaymentWorkflowID mirrors processPaymentWorkflowId.
const ProcessPaymentWorkflowID = "process-payment-workflow"

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case string:
		return t != ""
	case bool:
		return t
	case float64:
		return t != 0
	}
	return true
}

// ProcessPaymentWorkflow mirrors processPaymentWorkflow: a webhook action
// (WebhookActionResult) captures the payment, authorizes the session or
// completes the cart, holding the cart's lock while it changes the payment.
var ProcessPaymentWorkflow = composer.CreateWorkflow(ProcessPaymentWorkflowID,
	func(e *composer.Execution, input *dal.Record) (any, error) {
		data := asRec(g(input, "data"))
		sessionID := g(data, "session_id")
		amount := g(data, "amount")
		action := g(input, "action")

		graph := func(name, entity string, fields []string, filters *dal.Record, isList bool) (commonsteps.QueryGraphResult, error) {
			in := commonsteps.UseQueryGraphStepInput{GraphInput: query.GraphInput{Entity: entity, Fields: fields, Filters: filters}}
			if !isList {
				f := false
				in.IsList = &f
			}
			return commonsteps.UseQueryGraphStep.Config(name, composer.StepOptions{}).Run(e, in)
		}

		paymentRes, err := graph("payment-query", "payment", []string{"id"}, kv("payment_session_id", sessionID), true)
		if err != nil {
			return nil, err
		}
		paymentData := recs(paymentRes.Data)
		sessionRes, err := graph("payment-session-query", "payment_session", []string{"payment_collection_id"}, kv("id", sessionID), true)
		if err != nil {
			return nil, err
		}
		sessions := recs(sessionRes.Data)
		var paymentCollectionID any
		if len(sessions) > 0 {
			paymentCollectionID = g(sessions[0], "payment_collection_id")
		}
		// when("cart-payment-query-when-payment-collection")
		var cartPCRes commonsteps.QueryGraphResult
		if truthy(paymentCollectionID) {
			cartPCRes, err = graph("cart-payment-query", "cart_payment_collection", []string{"cart_id"}, kv("payment_collection_id", paymentCollectionID), true)
			if err != nil {
				return nil, err
			}
		}
		cartPaymentCollection := recs(cartPCRes.Data)
		// A webhook action without a session id, or with the id of a session
		// that no longer exists, cannot be tied to a cart.
		var cartID any
		if truthy(sessionID) && len(sessions) > 0 && len(cartPaymentCollection) > 0 {
			cartID = g(cartPaymentCollection[0], "cart_id")
		}
		// when("cart-order-query-when-cart")
		var orderRes commonsteps.QueryGraphResult
		if truthy(cartID) {
			orderRes, err = graph("cart-order-query", "order_cart", []string{"id"}, kv("cart_id", cartID), false)
			if err != nil {
				return nil, err
			}
		}
		order := asRec(orderRes.Data)

		hasSession := truthy(sessionID)
		sid, _ := sessionID.(string)

		// when("lock-cart-when-available")
		cartKey, _ := cartID.(string)
		if cartKey != "" {
			if _, err := lockingsteps.AcquireLockStep.Run(e, lockingsteps.AcquireLockStepInput{Key: lockingsteps.Key(cartKey), Timeout: 30, TTL: 120}); err != nil {
				return nil, err
			}
		}

		if hasSession && action == paymenttypes.ActionSuccessful && len(paymentData) > 0 {
			c := dal.NewRecord()
			c.Set("payment_id", g(paymentData[0], "id"))
			c.Set("amount", amount)
			if _, err := CapturePaymentWorkflow.RunAsStepNamed(e, "capture-payment", c); err != nil {
				return nil, err
			}
		}

		if hasSession && action == paymenttypes.ActionSuccessful && len(paymentData) == 0 {
			autocapturePayment, err := paymentsteps.AuthorizePaymentSessionStep.Config("authorize-payment-session-autocapture", composer.StepOptions{}).
				Run(e, paymentsteps.AuthorizePaymentSessionStepInput{ID: sid, Context: dal.NewRecord()})
			if err != nil {
				return nil, err
			}
			// A deferred authorization returns no payment to capture yet.
			if autocapturePayment != nil {
				c := dal.NewRecord()
				c.Set("payment_id", g(autocapturePayment, "id"))
				c.Set("amount", amount)
				if _, err := CapturePaymentWorkflow.RunAsStepNamed(e, "capture-payment-autocapture", c); err != nil {
					return nil, err
				}
			}
		}

		// Without a cart, the session is authorized here; with one, the
		// complete cart workflow authorizes it.
		if !truthy(cartID) && action == paymenttypes.ActionAuthorized && hasSession {
			if _, err := paymentsteps.AuthorizePaymentSessionStep.Config("authorize-payment-session", composer.StepOptions{}).
				Run(e, paymentsteps.AuthorizePaymentSessionStepInput{ID: sid, Context: dal.NewRecord()}); err != nil {
				return nil, err
			}
		}

		// An order created with a pending authorization gets its payment.
		if order != nil && len(paymentData) == 0 && truthy(cartID) && action == paymenttypes.ActionAuthorized && hasSession {
			if _, err := paymentsteps.AuthorizePaymentSessionStep.Config("authorize-payment-session-deferred", composer.StepOptions{}).
				Run(e, paymentsteps.AuthorizePaymentSessionStepInput{ID: sid, Context: dal.NewRecord()}); err != nil {
				return nil, err
			}
		}

		// when("release-lock-cart-when-available"): released before the
		// completion to prevent dead locks
		if cartKey != "" {
			if _, err := lockingsteps.ReleaseLockStep.Run(e, lockingsteps.ReleaseLockStepInput{Key: lockingsteps.Key(cartKey)}); err != nil {
				return nil, err
			}
		}

		if hasSession && truthy(cartID) && order == nil {
			cid, _ := cartID.(string)
			if _, err := paymentsteps.CompleteCartAfterPaymentStep.Config("", composer.StepOptions{ContinueOnPermanentFailure: true}).
				Run(e, paymentsteps.CompleteCartAfterPaymentStepInput{CartID: cid}); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
