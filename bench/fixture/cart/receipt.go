package cart

import (
	"fmt"
	"strings"
)

// Receipt renders one line per item, then the total.
func Receipt(items []Item) string {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "%d x %s  %s\n", it.Qty, it.Name, money(it.Price))
	}
	fmt.Fprintf(&b, "TOTAL  %s\n", money(Total(items)))
	return b.String()
}

func money(cents int) string {
	return fmt.Sprintf("%d.%d", cents/100, cents%100)
}
