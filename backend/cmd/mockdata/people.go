package main

import (
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// person is one invented account. key is how the rest of the mock data refers
// to them, and the end of their id.
type person struct {
	key, first, last string
	merchant         bool
	voter            bool
	discoverable     bool
}

var people = []person{
	// SFLuv staff, in the house organization.
	{key: "mina", first: "Mina", last: "Okafor", voter: true, discoverable: true},
	{key: "theo", first: "Theo", last: "Lindqvist", voter: true},
	{key: "priya", first: "Priya", last: "Raman", voter: true},
	// People who run partner organizations.
	{key: "rosa", first: "Rosa", last: "Delgado", voter: true, discoverable: true},
	{key: "sam", first: "Sam", last: "Whitfield", voter: true},
	{key: "lena", first: "Lena", last: "Kowalski", voter: true},
	{key: "omar", first: "Omar", last: "Haddad"},
	// Merchants.
	{key: "june", first: "June", last: "Park", merchant: true, discoverable: true},
	{key: "mateo", first: "Mateo", last: "Ruiz", merchant: true},
	{key: "grace", first: "Grace", last: "Abara", merchant: true, discoverable: true},
	{key: "felix", first: "Felix", last: "Moreau", merchant: true},
	{key: "ivy", first: "Ivy", last: "Tran", merchant: true},
	{key: "noah", first: "Noah", last: "Bergman", merchant: true}, // waiting for approval
	// Improvers.
	{key: "ada", first: "Ada", last: "Nwosu", voter: true, discoverable: true},
	{key: "ben", first: "Ben", last: "Castellano"},
	{key: "carla", first: "Carla", last: "Mendes", discoverable: true},
	{key: "dev", first: "Dev", last: "Patel"},
	{key: "elle", first: "Elle", last: "Sørensen"}, // a name outside ASCII, on purpose
	{key: "frank", first: "Frank", last: "Yu"},     // waiting for approval
	// Volunteers and shoppers.
	{key: "hana", first: "Hana", last: "Sato", discoverable: true},
	{key: "kofi", first: "Kofi", last: "Mensah", discoverable: true},
	{key: "maya", first: "Maya", last: "Cohen", discoverable: true},
	{key: "nick", first: "Nick", last: "Petrov"},
	{key: "zoe", first: "Zoe", last: "Martin-Castillo de la Fuente"}, // a long name, on purpose
}

func (p person) name() string { return p.first + " " + p.last }

// id can't be signed in as: Privy never issues one shaped like this. Use
// dev-up's prank menu to see the app as any of them.
func (p person) id() string { return userID(p.key) }

func (p person) email() string {
	return p.key + "." + strings.ToLower(strings.FieldsFunc(asciiOnly(p.last), func(r rune) bool { return r == ' ' || r == '-' })[0]) + "@example.com"
}

func userID(key string) string { return "did:privy:mock-" + key }

// address is a wallet nobody holds the key to: the hash of a label.
func address(label string) string {
	return common.BytesToAddress(crypto.Keccak256([]byte("sfluv mock wallet: " + label))[12:]).Hex()
}

// txHash is a transaction that never happened.
func txHash(label string) string {
	return common.BytesToHash(crypto.Keccak256([]byte("sfluv mock transaction: " + label))).Hex()
}

// asciiOnly is for email addresses, web addresses and the picture font.
func asciiOnly(s string) string {
	s = strings.NewReplacer("ø", "o", "é", "e", "í", "i").Replace(s)
	return strings.Map(func(r rune) rune {
		if r > 127 {
			return -1
		}
		return r
	}, s)
}

func find(key string) person {
	for _, p := range people {
		if p.key == key {
			return p
		}
	}
	panic("no mock person called " + key)
}
