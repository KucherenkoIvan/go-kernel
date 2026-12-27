package totals

import "os"

type Totals struct{}

func (Totals) Total() (int, error) {
	b, err := os.ReadFile("total")
	return len(b), err
}
