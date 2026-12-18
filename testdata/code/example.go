package example

import "fmt"

// Limit is exported.
const Limit = 10

const (
	a = iota
	b
)

var debug bool

// Shape has an area.
type Shape interface {
	Area() float64
}

// Square is a shape.
type Square struct {
	Side float64
}

// ID is a named type.
type ID string

// Area implements Shape.
func (s *Square) Area() float64 {
	return s.Side * s.Side
}

// Map applies f to every item.
func Map[T, U any](items []T, f func(T) U) []U {
	out := make([]U, 0, len(items))
	for _, it := range items {
		out = append(out, f(it))
	}
	return out
}

func describe(s Shape) string {
	return fmt.Sprintf("%.1f", s.Area())
}
