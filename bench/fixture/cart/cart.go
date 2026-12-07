// Package cart prices a shopping cart. Amounts are in cents.
package cart

// Item is one line of the cart.
type Item struct {
	Name  string
	Price int // cents per unit
	Qty   int
}

// Subtotal is the price of all items before the discount.
func Subtotal(items []Item) int {
	sum := 0
	for _, it := range items {
		sum += it.Price
	}
	return sum
}
