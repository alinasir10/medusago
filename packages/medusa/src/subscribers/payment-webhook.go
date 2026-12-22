// Package subscribers mirrors packages/medusa/src/subscribers.
package subscribers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	paymentworkflows "github.com/hitkey-io/medusago/packages/core/core-flows/src/payment/workflows"
	paymenttypes "github.com/hitkey-io/medusago/packages/core/types/src/payment"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	utilsmodulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
	"github.com/hitkey-io/medusago/packages/core/workflows-sdk/src/utils/composer"
)

// WebhookFailedEvent mirrors PaymentEvents.WEBHOOK_FAILED.
const WebhookFailedEvent = "payment.webhook_failed"

type webhookActions interface {
	GetWebhookActionAndData(ctx context.Context, provider string, payload any) (*dal.Record, error)
}

// PaymentWebhookHandler mirrors paymentWebhookhandler: events without a
// session id or with an action processPaymentWorkflow does not handle are
// ignored; the others run processPaymentWorkflow through the workflow
// engine. A failure is also emitted as payment.webhook_failed.
func PaymentWebhookHandler(ctx context.Context, c composer.Container, data any) error {
	input, _ := data.(*dal.Record)
	if input == nil {
		return nil
	}
	err := processWebhook(ctx, c, input)
	if err != nil {
		emitWebhookFailed(ctx, c, input, err)
	}
	return err
}

// emitWebhookFailed mirrors emitWebhookFailed.
func emitWebhookFailed(ctx context.Context, c composer.Container, input *dal.Record, err error) {
	bus, _ := c.Resolve(utilsmodulessdk.EVENT_BUS).(composer.EventBus)
	if bus == nil {
		return
	}
	details := dal.NewRecord()
	details.Set("name", "Error")
	details.Set("message", err.Error())
	var me *common.MedusaError
	if errors.As(err, &me) {
		details.Set("type", me.Type)
		if me.Code != "" {
			details.Set("code", me.Code)
		}
	}
	data := dal.NewRecord()
	for _, k := range []string{"provider", "payload"} {
		if v, ok := input.Get(k); ok {
			data.Set(k, v)
		}
	}
	data.Set("error", details)
	if emitErr := bus.Emit(ctx, []composer.Message{{Name: WebhookFailedEvent, Data: data}}); emitErr != nil {
		if logger, ok := c.Resolve(common.ContainerRegistrationKeys.LOGGER).(*slog.Logger); ok {
			logger.Error(fmt.Sprintf("Failed to emit %s: %s", WebhookFailedEvent, emitErr.Error()))
		}
	}
}

func processWebhook(ctx context.Context, c composer.Container, input *dal.Record) error {
	svc, _ := c.Resolve(utilsmodulessdk.PAYMENT).(webhookActions)
	if svc == nil {
		return nil
	}
	provider, _ := input.Get("provider")
	payload, _ := input.Get("payload")
	processed, err := svc.GetWebhookActionAndData(ctx, fmt.Sprint(provider), payload)
	if err != nil {
		return err
	}
	d, _ := processed.Get("data")
	pd, _ := d.(*dal.Record)
	if pd == nil {
		return nil
	}
	if sid, _ := pd.Get("session_id"); sid == nil || sid == "" {
		return nil
	}
	switch action, _ := processed.Get("action"); action {
	case paymenttypes.ActionNotSupported, paymenttypes.ActionCanceled, paymenttypes.ActionFailed, paymenttypes.ActionRequiresMore,
		paymenttypes.ActionPendingAuthorization, paymenttypes.ActionPending:
		return nil
	}
	_, _, err = composer.RunByID(ctx, c, paymentworkflows.ProcessPaymentWorkflowID, processed, composer.RunOptions{Notify: true})
	return err
}
