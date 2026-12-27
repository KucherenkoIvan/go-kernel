package main

import (
	"example.com/broken/internal/features/audit"
	"example.com/broken/internal/features/stock"
	"example.com/broken/internal/helpers"
	"example.com/broken/internal/loop"
	"example.com/broken/internal/smtp"
	"example.com/broken/internal/tools"
)

func main() {
	audit.New()
	stock.New()
	helpers.Greet()
	helpers.Greet()
	loop.Run(nil)
	report()
}

func report() {
	tools.Print() // want entry-past-use-cases
	tools.Print()
	tools.Each([]*tools.Opening{{By: &smtp.Client{}}})
}
