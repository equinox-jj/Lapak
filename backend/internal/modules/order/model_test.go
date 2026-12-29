package order

import "testing"

// Every pair of statuses, as in the lifecycle diagram. The checkout module moves
// orders that await payment, so here they go nowhere.
func TestLifecycle(t *testing.T) {
	allowed := map[[2]Status]bool{
		{Paid, Processing}:      true,
		{Paid, Cancelled}:       true,
		{Processing, Shipped}:   true,
		{Processing, Cancelled}: true,
		{Shipped, Delivered}:    true,
		{Delivered, Completed}:  true,
	}

	all := []Status{AwaitingPayment, Paid, Processing, Shipped, Delivered, Completed, Cancelled}
	for _, from := range all {
		for _, to := range all {
			if got := from.check(to) == nil; got != allowed[[2]Status{from, to}] {
				t.Errorf("%s to %s: allowed is %v", from, to, got)
			}
		}
	}
}
