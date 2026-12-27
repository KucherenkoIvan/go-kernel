package money

type Amount int

func (a Amount) Zero() bool { return a == 0 }
