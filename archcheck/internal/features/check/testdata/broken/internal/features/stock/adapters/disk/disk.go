package disk

type Room int

type Disk struct{}

func (d *Disk) Room() Room { return 1 }
