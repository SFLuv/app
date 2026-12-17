package main

import "fmt"

// printTransfers lists payments for dev-up to send on its local chain, one per
// line as "from to amount": wallets would otherwise open on no balance and no
// history. "faucet" stands for the local faucet, whose address dev-up knows.
// Amounts are base units; SFLUV has six decimals.
func printTransfers() {
	pay := func(from, to string, sfluv float64) { fmt.Println(from, to, baseUnits(sfluv)) }

	// Rewards first, so there's money to spend.
	for i, key := range []string{"hana", "kofi", "maya", "nick", "zoe", "ada", "ben", "carla", "dev", "elle", "mina", "rosa"} {
		pay("faucet", address(key), float64(120+15*i))
	}
	for _, p := range []struct {
		from, shop string
		sfluv, tip float64
	}{
		{"hana", "Persimmon & Pine Café", 8.5, 1.5},
		{"kofi", "Taquería Tres Nubes", 14.25, 3},
		{"maya", "Halfmoon Books", 22, 0},
		{"ada", "Persimmon & Pine Café", 6.75, 1},
		{"ben", "Foghorn Cycles", 45, 0},
		{"zoe", "Persimmon Bakehouse", 11, 2},
		{"elle", "Dogpatch Noodle Counter", 17.5, 3.5},
		{"dev", "Moreau Produce", 31.2, 0},
		{"mina", "Halfmoon Print Shop", 60, 0},
	} {
		pay(address(p.from), address(p.shop+" till"), p.sfluv)
		if p.tip > 0 {
			pay(address(p.from), address(p.shop+" tips"), p.tip)
		}
	}
	// And between people.
	pay(address("hana"), address("kofi"), 12)
	pay(address("kofi"), address("maya"), 4)
	pay(address("ada"), address("ben"), 20)
}
