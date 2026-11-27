package sample

import (
	"fmt"
	"io"
)

// Answer is the answer.
const Answer = 42

const (
	A = iota
	B
)

// Box holds things.
type Box struct {
	// Items are the things.
	Items []string
	io.Reader
}

type Shape interface {
	Area() float64
}

// New makes a Box.
func New() *Box { return &Box{} }

func (b *Box) Len() int {
	return len(b.Items)
}

var x, y = 1, 2

func init() { fmt.Println(x, y) }
