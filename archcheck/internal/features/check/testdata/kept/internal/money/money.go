//archcheck:domain-may-import another module uses it too, so it can't be shared domain
package money

type Amount int

func (a Amount) Zero() bool { return a == 0 }
