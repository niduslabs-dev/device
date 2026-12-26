package ios

import (
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

func TestCustomValues(t *testing.T) {
	const top = 600
	for name, test := range map[string]struct {
		element protocol.Element
		want    string
	}{
		"an amount":                     {protocol.Element{Role: "other", Label: "Expense amount", Value: "₹45.50"}, "₹45.50"},
		"an empty amount":               {protocol.Element{Role: "other", Label: "Expense amount", Value: "Empty"}, "Empty"},
		"a star rating":                 {protocol.Element{Role: "other", Label: "Rating", Value: "4 of 5"}, "4 of 5"},
		"a middle dot":                  {protocol.Element{Role: "other", Label: "Trip", Value: "Food · 3 people"}, "Food · 3 people"},
		"shipping, not a pin":           {protocol.Element{Role: "other", Label: "Shipping", Value: "Free"}, "Free"},
		"repeats its label":             {protocol.Element{Role: "other", Label: "Total  45", Value: "Total 45"}, ""},
		"scroll bar":                    {protocol.Element{Role: "other", Label: "Vertical scroll bar, 2 pages", Value: "0%"}, ""},
		"masked":                        {protocol.Element{Role: "other", Label: "Amount", Value: "••••"}, ""},
		"masked but for the last":       {protocol.Element{Role: "other", Label: "Amount", Value: "•••4"}, ""},
		"masked with spaces":            {protocol.Element{Role: "other", Label: "Amount", Value: "* * *"}, ""},
		"password by label":             {protocol.Element{Role: "other", Label: "New password", Value: "hunter22"}, ""},
		"passcode by label":             {protocol.Element{Role: "other", Label: "Passcode", Value: "1234"}, ""},
		"PIN by label":                  {protocol.Element{Role: "other", Label: "Your PIN", Value: "1234"}, ""},
		"pin by id":                     {protocol.Element{Role: "other", Label: "Digits", ID: "login-pin", Value: "1234"}, ""},
		"over a password field":         {protocol.Element{Role: "other", Label: "Digits", Value: "1234", Y: 410}, ""},
		"above the keyboard's top":      {protocol.Element{Role: "other", Label: "Q", Value: "q", Y: top + 20, Order: 5}, ""},
		"id pinInput":                   {protocol.Element{Role: "other", Label: "Digits", ID: "pinInput", Value: "1234"}, ""},
		"id pin_input":                  {protocol.Element{Role: "other", Label: "Digits", ID: "pin_input", Value: "1234"}, ""},
		"id loginPin":                   {protocol.Element{Role: "other", Label: "Digits", ID: "loginPin", Value: "1234"}, ""},
		"id cvvField":                   {protocol.Element{Role: "other", Label: "Digits", ID: "cvvField", Value: "1234"}, ""},
		"id CVVField":                   {protocol.Element{Role: "other", Label: "Digits", ID: "CVVField", Value: "1234"}, ""},
		"id card_cvv_field":             {protocol.Element{Role: "other", Label: "Digits", ID: "card_cvv_field", Value: "1234"}, ""},
		"id otpInput":                   {protocol.Element{Role: "other", Label: "Digits", ID: "otpInput", Value: "1234"}, ""},
		"id user-pin":                   {protocol.Element{Role: "other", Label: "Digits", ID: "user-pin", Value: "1234"}, ""},
		"id pin1":                       {protocol.Element{Role: "other", Label: "Digits", ID: "pin1", Value: "1234"}, ""},
		"id cardCVV2":                   {protocol.Element{Role: "other", Label: "Digits", ID: "cardCVV2", Value: "1234"}, ""},
		"label Verification code":       {protocol.Element{Role: "other", Label: "Verification code", Value: "1234"}, ""},
		"label One-time code":           {protocol.Element{Role: "other", Label: "One-time code", Value: "1234"}, ""},
		"label Enter your 4-digit code": {protocol.Element{Role: "other", Label: "Enter your 4-digit code", Value: "1234"}, ""},
		"label PINs":                    {protocol.Element{Role: "other", Label: "PINs", Value: "1234"}, ""},
		"label Security code":           {protocol.Element{Role: "other", Label: "Security code", Value: "1234"}, ""},
		"label Card CVV":                {protocol.Element{Role: "other", Label: "Card CVV", Value: "1234"}, ""},
		"value • • • 4":                 {protocol.Element{Role: "other", Label: "Amount", Value: "• • • 4"}, ""},
		"value •4":                      {protocol.Element{Role: "other", Label: "Amount", Value: "•4"}, ""},
		"value * * 4":                   {protocol.Element{Role: "other", Label: "Amount", Value: "* * 4"}, ""},
		"value **4":                     {protocol.Element{Role: "other", Label: "Amount", Value: "**4"}, ""},
		"value ● 4":                     {protocol.Element{Role: "other", Label: "Amount", Value: "● 4"}, ""},
		"value ∙4":                      {protocol.Element{Role: "other", Label: "Amount", Value: "∙4"}, ""},
		"value · · ·":                   {protocol.Element{Role: "other", Label: "Amount", Value: "· · ·"}, ""},
		"kept Shipping":                 {protocol.Element{Role: "other", Label: "Row", ID: "Shipping", Value: "Free"}, "Free"},
		"kept shippingInput":            {protocol.Element{Role: "other", Label: "Row", ID: "shippingInput", Value: "Free"}, "Free"},
		"kept Spinner":                  {protocol.Element{Role: "other", Label: "Row", ID: "Spinner", Value: "Free"}, "Free"},
		"kept Opinion":                  {protocol.Element{Role: "other", Label: "Row", ID: "Opinion", Value: "Free"}, "Free"},
		"kept optional_topping":         {protocol.Element{Role: "other", Label: "Row", ID: "optional_topping", Value: "Free"}, "Free"},
		"kept product":                  {protocol.Element{Role: "other", Label: "Sum", Value: "5 * 3"}, "5 * 3"},
		"a button's":                    {protocol.Element{Role: "button", Label: "Mode", Value: "dark"}, "dark"},
		"a field's":                     {protocol.Element{Role: "text-field", Label: "Password hint", Value: "dog"}, "dog"},
	} {
		element := test.element
		element.Width, element.Height = 300, 40
		screen := customValues([]protocol.Element{
			element,
			{Role: "secure-text-field", Label: "Password", Value: "••••", Y: 400, Width: 300, Height: 40},
			{Role: "keyboard", Y: top, Width: 400, Height: 270, Order: 4, End: 9},
		})
		if screen[0].Value != test.want {
			t.Errorf("%s: got %q, want %q", name, screen[0].Value, test.want)
		}
		if screen[1].Value != "••••" {
			t.Errorf("%s: the password field printed %q", name, screen[1].Value)
		}
	}
}
