// Package money writes amounts the way the API shows them.
package money

import (
	"strconv"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

// Currency is the only one there is.
const Currency = "IDR"

func Body(rupiah int64) openapi.Money {
	return openapi.Money{Amount: strconv.FormatInt(rupiah, 10), Currency: Currency}
}
