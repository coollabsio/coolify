package apiwrite

import (
	"crypto/rand"
	_ "embed"
	"math/big"
	"slices"
	"strings"
)

// The adjectives and nouns of nubs/random-name-generator (MIT license, Copyright
// (c) 2014-2016 Spencer Rinehart), one line for each.
//
//go:embed random_names.txt
var randomNames string

// RandomName is generate_random_name(): "bold-banana-<public id>".
func RandomName() (string, error) {
	id, err := NewPublicID()
	if err != nil {
		return "", err
	}
	adjectives, nouns, _ := strings.Cut(randomNames, "\n")
	adjective, err := pick(strings.Fields(adjectives))
	if err != nil {
		return "", err
	}
	noun, err := pick(slices.DeleteFunc(strings.Fields(nouns), func(noun string) bool { return noun[0] != adjective[0] }))
	return adjective + "-" + noun + "-" + id, err
}

func pick(words []string) (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(words))))
	if err != nil {
		return "", err
	}
	return words[n.Int64()], nil
}
