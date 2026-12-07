package cart

import "testing"

func TestSubtotalCountsQuantity(t *testing.T) {
	got := Subtotal([]Item{{Name: "pen", Price: 150, Qty: 3}})
	if got != 450 {
		t.Errorf("Subtotal = %d, want 450", got)
	}
}

func TestDiscountAtThreshold(t *testing.T) {
	if got := Discount(10000); got != 1000 {
		t.Errorf("Discount(10000) = %d, want 1000", got)
	}
}

func TestReceipt(t *testing.T) {
	got := Receipt([]Item{{Name: "pen", Price: 105, Qty: 2}})
	want := "2 x pen  2.10\nTOTAL  2.10\n"
	if got != want {
		t.Errorf("Receipt = %q, want %q", got, want)
	}
}
