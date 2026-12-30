package money

import (
	"strconv"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/validate"
)

// Max is the highest amount a client can send. It leaves room for order totals.
const Max = 1_000_000_000_000

// Input is an amount as the client wrote it, not checked yet.
type Input struct{ Amount, Currency string }

// Check returns whole rupiah (BR-CAT-5).
func (in Input) Check(v *validate.Fields, name string) int64 {
	if in == (Input{}) {
		v.Add(apperr.Field{Name: name, Code: "REQUIRED", Message: "This field is required."})
		return 0
	}

	if in.Currency != Currency {
		v.Add(apperr.Field{Name: name + ".currency", Code: "INVALID_FORMAT", Message: "Must be " + Currency + "."})
	}

	amount, err := strconv.ParseUint(in.Amount, 10, 63) // refuses signs, spaces and decimals
	if err != nil || amount > Max {
		v.Add(apperr.Field{
			Name:    name + ".amount",
			Code:    "INVALID_FORMAT",
			Message: "Must be a whole number from 0 to " + strconv.Itoa(Max) + ".",
		})
		return 0
	}

	return int64(amount)
}
