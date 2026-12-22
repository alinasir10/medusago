// Package utils mirrors api/admin/promotions/utils.
package utils

import (
	"fmt"
	"strings"

	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
)

func rec(kv ...any) *dal.Record {
	r := dal.NewRecord()
	for i := 0; i+1 < len(kv); i += 2 {
		r.Set(kv[i].(string), kv[i+1])
	}
	return r
}

// OperatorsMap mirrors operatorsMap.
var OperatorsMap = map[string]*dal.Record{
	"in": rec("id", "in", "value", "in", "label", "In"),
	"eq": rec("id", "eq", "value", "eq", "label", "Equals"),
	"ne": rec("id", "ne", "value", "ne", "label", "Not In"),
}

func allOperators() []any {
	return []any{OperatorsMap["in"], OperatorsMap["eq"], OperatorsMap["ne"]}
}

func attribute(id, value, label string) *dal.Record {
	return rec("id", id, "value", value, "label", label, "required", false, "field_type", "multiselect", "operators", allOperators())
}

func ruleAttributes() []*dal.Record {
	return []*dal.Record{
		attribute("customer_group", "customer.groups.id", "Customer Group"),
		attribute("customer", "customer.id", "Customer"),
		attribute("region", "region.id", "Region"),
		attribute("country", "shipping_address.country_code", "Country"),
		attribute("sales_channel", "sales_channel_id", "Sales Channel"),
	}
}

func itemsAttributes() []*dal.Record {
	return []*dal.Record{
		attribute("product", "items.product.id", "Product"),
		attribute("product_category", "items.product.categories.id", "Product Category"),
		attribute("product_collection", "items.product.collection_id", "Product Collection"),
		attribute("product_type", "items.product.type_id", "Product Type"),
		attribute("product_tag", "items.product.tags.id", "Product Tag"),
	}
}

func shippingMethodsAttributes() []*dal.Record {
	return []*dal.Record{attribute("shipping_option_type", "shipping_methods.shipping_option.shipping_option_type_id", "Shipping Option Type")}
}

func currencyRule(required bool) *dal.Record {
	return rec("id", "currency_code", "value", "currency_code", "label", "Currency Code", "field_type", "select",
		"required", required, "disguised", true, "hydrate", true, "operators", []any{OperatorsMap["eq"]})
}

func numberRule(id, label string) *dal.Record {
	return rec("id", id, "value", id, "label", label, "field_type", "number", "required", true, "disguised", true, "operators", []any{OperatorsMap["eq"]})
}

// RuleAttributesMap mirrors getRuleAttributesMap.
func RuleAttributesMap(promotionType, methodType, targetType any) map[string][]*dal.Record {
	m := map[string][]*dal.Record{"rules": ruleAttributes()}
	if targetType == "shipping_methods" {
		m["target-rules"] = shippingMethodsAttributes()
		m["buy-rules"] = shippingMethodsAttributes()
	} else {
		m["target-rules"] = itemsAttributes()
		m["buy-rules"] = itemsAttributes()
	}
	m["rules"] = append(m["rules"], currencyRule(methodType == "fixed"))
	if promotionType == "buyget" {
		m["buy-rules"] = append(m["buy-rules"], numberRule("buy_rules_min_quantity", "Minimum quantity of items"))
		m["target-rules"] = append(m["target-rules"], numberRule("apply_to_quantity", "Quantity of items promotion will apply to"))
	}
	return m
}

// QueryConfiguration mirrors one entry of ruleQueryConfigurations.
type QueryConfiguration struct {
	EntryPoint, LabelAttr, ValueAttr string
	// LabelFormatter builds the label from more than LabelAttr, when it alone
	// cannot tell two values apart.
	LabelFormatter *LabelFormatter
}

// LabelFormatter mirrors labelFormatter: Fields are retrieved in addition to
// the label and value attributes.
type LabelFormatter struct {
	Fields []string
	Format func(row *dal.Record) any
}

// ValueFields mirrors getRuleValueFields.
func (c QueryConfiguration) ValueFields() []string {
	fields := []string{c.LabelAttr, c.ValueAttr}
	if c.LabelFormatter != nil {
		fields = append(fields, c.LabelFormatter.Fields...)
	}
	return fields
}

// ValueLabel mirrors getRuleValueLabel.
func (c QueryConfiguration) ValueLabel(row *dal.Record) any {
	if c.LabelFormatter != nil {
		if label := c.LabelFormatter.Format(row); label != nil {
			return label
		}
	}
	if row == nil {
		return nil
	}
	label, _ := row.Get(c.LabelAttr)
	return label
}

// formatCustomerLabel mirrors formatCustomerLabel: a customer's email is only
// unique per has_account, so a guest and a registered customer can share it,
// and the label says which one has no account, e.g.
// "jane@example.com (Jane Doe, no account)".
func formatCustomerLabel(row *dal.Record) any {
	str := func(key string) string {
		v, _ := row.Get(key)
		s, _ := v.(string)
		return s
	}
	var names, details []string
	for _, k := range []string{"first_name", "last_name"} {
		if v := str(k); v != "" {
			names = append(names, v)
		}
	}
	if len(names) > 0 {
		details = append(details, strings.Join(names, " "))
	}
	if hasAccount, _ := row.Get("has_account"); hasAccount != true {
		details = append(details, "no account")
	}
	identifier, _ := row.Get("email")
	if identifier == nil {
		identifier, _ = row.Get("id")
	}
	if len(details) == 0 {
		return identifier
	}
	return fmt.Sprintf("%v (%s)", identifier, strings.Join(details, ", "))
}

// RuleQueryConfigurations mirrors ruleQueryConfigurations.
var RuleQueryConfigurations = map[string]QueryConfiguration{
	"region":         {EntryPoint: "region", LabelAttr: "name", ValueAttr: "id"},
	"currency_code":  {EntryPoint: "currency", LabelAttr: "name", ValueAttr: "code"},
	"customer_group": {EntryPoint: "customer_group", LabelAttr: "name", ValueAttr: "id"},
	"customer": {EntryPoint: "customer", LabelAttr: "email", ValueAttr: "id",
		LabelFormatter: &LabelFormatter{Fields: []string{"first_name", "last_name", "has_account"}, Format: formatCustomerLabel}},
	"sales_channel":        {EntryPoint: "sales_channel", LabelAttr: "name", ValueAttr: "id"},
	"country":              {EntryPoint: "country", LabelAttr: "display_name", ValueAttr: "iso_2"},
	"product":              {EntryPoint: "product", LabelAttr: "title", ValueAttr: "id"},
	"product_category":     {EntryPoint: "product_category", LabelAttr: "name", ValueAttr: "id"},
	"product_collection":   {EntryPoint: "product_collection", LabelAttr: "title", ValueAttr: "id"},
	"product_type":         {EntryPoint: "product_type", LabelAttr: "value", ValueAttr: "id"},
	"product_tag":          {EntryPoint: "product_tag", LabelAttr: "value", ValueAttr: "id"},
	"shipping_option_type": {EntryPoint: "shipping_option_type", LabelAttr: "label", ValueAttr: "id"},
}

// ValidateRuleType mirrors validateRuleType.
func ValidateRuleType(ruleType string) error {
	switch strings.Join(strings.Split(ruleType, "-"), "_") {
	case "rules", "target_rules", "buy_rules":
		return nil
	}
	return common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA, fmt.Sprintf("Invalid param rule_type (%s)", ruleType))
}

// ValidateRuleAttribute mirrors validateRuleAttribute.
func ValidateRuleAttribute(ruleType, ruleAttributeID string, promotionType, methodType, targetType any) error {
	for _, a := range RuleAttributesMap(promotionType, methodType, targetType)[ruleType] {
		if v, _ := a.Get("id"); v == ruleAttributeID {
			return nil
		}
	}
	return common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA, fmt.Sprintf("Invalid rule attribute - %s", ruleAttributeID))
}
