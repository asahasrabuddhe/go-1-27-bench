package jsonv2demo

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"fmt"
)

// The document the redaction work runs over: a payment webhook, which is the
// canonical case for wanting to strip fields out of somebody else's JSON before
// it reaches a log. The receiver does not own the schema, the schema grows
// members without warning, and two of the fields must never be written down.
//
// Every value is derived from a fixed table or an index, so the encoded bytes
// are identical on every machine and every Go version. Nothing here reads the
// clock or a random source.

// PaymentEvent is the webhook envelope.
type PaymentEvent struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Created  string `json:"created"`
	Livemode bool   `json:"livemode"`

	// Sequence is deliberately larger than 2^53. A float64 cannot hold
	// 9007199254740993, so a map[string]any round trip returns
	// 9007199254740992 instead. The streaming redactor copies the digits.
	Sequence int64 `json:"sequence"`

	Customer      Customer          `json:"customer"`
	PaymentMethod PaymentMethod     `json:"payment_method"`
	Charge        Charge            `json:"charge"`
	LineItems     []LineItem        `json:"line_items"`
	Metadata      map[string]string `json:"metadata"`
}

// Customer carries one field that must not be logged.
type Customer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Since string `json:"since"`
}

// PaymentMethod carries two.
type PaymentMethod struct {
	ID             string  `json:"id"`
	Type           string  `json:"type"`
	Card           Card    `json:"card"`
	BillingAddress Address `json:"billing_address"`
}

// Card is the reason redaction exists.
type Card struct {
	Brand       string `json:"brand"`
	Number      string `json:"number"`
	CVC         string `json:"cvc"`
	ExpiryMonth int    `json:"exp_month"`
	ExpiryYear  int    `json:"exp_year"`
	Fingerprint string `json:"fingerprint"`
	Country     string `json:"country"`
}

// Address is redacted as a whole subtree rather than field by field, which is
// the case that shows SkipValue earning its keep.
type Address struct {
	Line1      string `json:"line1"`
	Line2      string `json:"line2"`
	City       string `json:"city"`
	PostalCode string `json:"postal_code"`
	Country    string `json:"country"`
}

// Charge holds the money, in minor units, as integers. Nothing here should pass
// through a float.
type Charge struct {
	ID            string `json:"id"`
	AmountMinor   int64  `json:"amount_minor"`
	Currency      string `json:"currency"`
	Captured      bool   `json:"captured"`
	Status        string `json:"status"`
	FailureCode   string `json:"failure_code,omitempty"`
	BalanceTxnID  string `json:"balance_transaction"`
	ReceiptNumber string `json:"receipt_number"`
}

// LineItem is one row of the basket.
type LineItem struct {
	SKU         string `json:"sku"`
	Description string `json:"description"`
	Quantity    int    `json:"quantity"`
	UnitMinor   int64  `json:"unit_amount_minor"`
	TaxRateBP   int    `json:"tax_rate_basis_points"`
	TotalMinor  int64  `json:"total_amount_minor"`
}

// PaymentEventLineItems is how many basket rows the benchmark payload carries.
// 64 keeps the document around 12 KB, big enough that the difference between
// streaming and materialising is not measurement noise, small enough to read
// in full when a test fails.
const PaymentEventLineItems = 64

// Fixed tables. Line items cycle through these by index.
var (
	itemDescriptions = []string{
		"Standing desk, electric, 160x80",
		"Monitor arm, dual, gas spring",
		"Mechanical keyboard, ISO layout",
		"Desk mat, recycled felt",
		"Cable tray, under-desk, 800mm",
		"Task chair, mesh back",
		"USB-C dock, 96W passthrough",
	}
	itemQuantities = []int{1, 1, 2, 1, 3, 1, 4, 2}
	itemTaxRates   = []int{2000, 2000, 2000, 500, 0}
)

// NewPaymentEvent builds the webhook payload with n line items.
func NewPaymentEvent(n int) PaymentEvent {
	items := make([]LineItem, n)
	for i := range items {
		qty := itemQuantities[i%len(itemQuantities)]
		unit := int64((i*1373)%48000 + 1200)
		rate := itemTaxRates[i%len(itemTaxRates)]
		gross := unit * int64(qty)
		items[i] = LineItem{
			SKU:         fmt.Sprintf("SKU-%06d", 100000+i*37),
			Description: itemDescriptions[i%len(itemDescriptions)],
			Quantity:    qty,
			UnitMinor:   unit,
			TaxRateBP:   rate,
			TotalMinor:  gross + gross*int64(rate)/10000,
		}
	}

	var total int64
	for _, it := range items {
		total += it.TotalMinor
	}

	return PaymentEvent{
		ID:       "evt_1P4kQ2Lm9XbTfR7aWc3dY8Zn",
		Type:     "payment_intent.succeeded",
		Created:  "2026-06-18T09:41:07Z",
		Livemode: true,
		Sequence: 9007199254740993,
		Customer: Customer{
			ID:    "cus_QhT4nR8vLpK2Ws",
			Name:  "Ajitem Sahasrabuddhe",
			Email: "ajitem.s@outlook.com",
			Since: "2019-11-03T14:22:51Z",
		},
		PaymentMethod: PaymentMethod{
			ID:   "pm_1P4kQ2Lm9XbTfR7aQr5tU6vW",
			Type: "card",
			Card: Card{
				Brand:       "visa",
				Number:      "4111111111111111",
				CVC:         "737",
				ExpiryMonth: 11,
				ExpiryYear:  2029,
				Fingerprint: "Xt5EWLLDS7FJjR1c",
				Country:     "GB",
			},
			BillingAddress: Address{
				Line1:      "14 Kingsway",
				Line2:      "Floor 3",
				City:       "London",
				PostalCode: "WC2B 6LH",
				Country:    "GB",
			},
		},
		Charge: Charge{
			ID:            "ch_3P4kQ2Lm9XbTfR7a0Nn8Hs1K",
			AmountMinor:   total,
			Currency:      "gbp",
			Captured:      true,
			Status:        "succeeded",
			BalanceTxnID:  "txn_3P4kQ2Lm9XbTfR7a0Nn8Hs1K",
			ReceiptNumber: "2617-4409",
		},
		LineItems: items,
		Metadata: map[string]string{
			"order_id": "ord_88213947",
			// A member name containing a slash, so the pointer that addresses it
			// has to be escaped as ~1. Redactor relies on Pointer.AppendToken to
			// get this right rather than concatenating strings.
			"internal/trace-id": "4bf92f3577b34da6a3ce929d0e0e4736",
			"channel":           "web",
		},
	}
}

// PaymentEventJSON is the encoded payload the redaction tests and benchmarks
// read. Encoded once at init so no benchmark pays for building it.
var PaymentEventJSON = mustMarshal(NewPaymentEvent(PaymentEventLineItems))

func mustMarshal(v any) []byte {
	b, err := jsonv1.Marshal(v)
	if err != nil {
		panic("jsonv2demo: encoding a fixed payload failed: " + err.Error())
	}
	return b
}

// SensitiveFields is the redaction set used throughout. Two scalar fields, one
// whole subtree, and one member whose name needs pointer escaping.
//
// It is a function rather than a package variable because a Redactor holds the
// map by reference, and a test that mutated a shared map would corrupt every
// other test in the package.
func SensitiveFields() map[jsontext.Pointer]string {
	return map[jsontext.Pointer]string{
		"/customer/email":                 "[redacted:email]",
		"/payment_method/card/number":     "[redacted:pan]",
		"/payment_method/card/cvc":        "[redacted:cvc]",
		"/payment_method/billing_address": "[redacted:address]",
		"/metadata/internal~1trace-id":    "[redacted:trace]",
	}
}
