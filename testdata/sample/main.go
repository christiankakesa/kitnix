package main

import (
	"fmt"
	"strings"
)

// Greeter says hello.
type Greeter struct {
	Name string
}

// Greet returns a greeting.
func (g Greeter) Greet() string {
	return "Hello, " + g.Name // TODO: localize
}

func shout(s string) string {
	return strings.ToUpper(s)
}

func main() {
	g := Greeter{Name: "kx"}
	fmt.Println(g.Greet())
	fmt.Println(shout(g.Greet()))
}
