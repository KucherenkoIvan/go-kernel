package ports

type TotalReader interface{ Total() (int, error) }
