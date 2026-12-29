package checkout

import "slices"

const defaultService = "regular"

type (
	// ShippingRate is a made-up price list, because there is no courier
	// integration.
	ShippingRate struct {
		Service string
		FirstKg int64 // rupiah
		ExtraKg int64 // rupiah for each further kilogram that was started
		MinDays int
		MaxDays int
	}

	// ShippingOption is what one service costs for one store's items.
	ShippingOption struct {
		Service          string
		Fee              int64 // rupiah
		MinDays, MaxDays int
	}
)

var shippingRates = []ShippingRate{
	{Service: defaultService, FirstKg: 18_000, ExtraKg: 8_000, MinDays: 2, MaxDays: 4},
	{Service: "express", FirstKg: 32_000, ExtraKg: 15_000, MinDays: 1, MaxDays: 2},
}

// shippingOptions depends only on the weight (BR-PRC-3).
func shippingOptions(grams int64) []ShippingOption {
	extraKg := max((grams+999)/1000-1, 0)
	options := make([]ShippingOption, len(shippingRates))
	for i, r := range shippingRates {
		options[i] = ShippingOption{
			Service: r.Service,
			Fee:     r.FirstKg + extraKg*r.ExtraKg,
			MinDays: r.MinDays,
			MaxDays: r.MaxDays,
		}
	}

	return options
}

func isShippingService(service string) bool {
	return slices.ContainsFunc(shippingRates, func(r ShippingRate) bool { return r.Service == service })
}
