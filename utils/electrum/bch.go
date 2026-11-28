package electrum

// BchChipnetEndpoints returns public Fulcrum servers for BCH chipnet (product testnet).
func BchChipnetEndpoints() []Endpoint {
	return []Endpoint{
		{Host: "chipnet.imaginary.cash", Port: 50002, TLS: true},
		{Host: "chipnet.bch.ninja", Port: 50002, TLS: true},
		{Host: "blackie.c3-soft.com", Port: 64002, TLS: true},
	}
}
