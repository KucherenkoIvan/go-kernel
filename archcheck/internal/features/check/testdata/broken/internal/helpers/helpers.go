package helpers // want package-outside-layers

import "fmt"

func Greet() { fmt.Println("open") }

func Leave() { fmt.Println("closed") }
