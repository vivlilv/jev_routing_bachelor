package cart

// Orders of 100.00 or more get 10% off.
const (
	discountFrom    = 10000
	discountPercent = 10
)

// Discount returns how much to take off a subtotal.
func Discount(subtotal int) int {
	if subtotal > discountFrom {
		return subtotal * discountPercent / 100
	}
	return 0
}

// Total is what the customer pays.
func Total(items []Item) int {
	sub := Subtotal(items)
	return sub - Discount(sub)
}
