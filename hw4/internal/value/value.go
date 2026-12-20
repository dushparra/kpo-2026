// Package value содержит общие неизменяемые значения предметной области.
package value

import (
	"crypto/rand"
	"errors"
	"strconv"
	"strings"
)

var (
	ErrInvalid  = errors.New("некорректные данные")
	ErrNotFound = errors.New("объект не найден")
	ErrConflict = errors.New("конфликт данных")
)

// MaxMoney ограничивает и отдельную операцию, и итоговый баланс в копейках.
const MaxMoney int64 = 9_000_000_000_000_000

type UserID struct{ number uint64 }

func ParseUserID(raw string) (UserID, error) {
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		return UserID{}, ErrInvalid
	}
	return UserID{number: n}, nil
}
func (id UserID) String() string { return strconv.FormatUint(id.number, 10) }
func (id UserID) Valid() bool    { return id.number != 0 }

type ID struct{ text string }

func NewID() ID { return ID{text: rand.Text()} }
func ParseID(raw string) (ID, error) {
	if len(raw) != 26 || !token(raw) {
		return ID{}, ErrInvalid
	}
	return ID{text: raw}, nil
}
func (id ID) String() string { return id.text }
func (id ID) Valid() bool    { return len(id.text) == 26 }

type Key struct{ text string }

func ParseKey(raw string) (Key, error) {
	if len(raw) == 0 || len(raw) > 128 || !token(raw) {
		return Key{}, ErrInvalid
	}
	return Key{text: raw}, nil
}
func (key Key) String() string { return key.text }

func token(raw string) bool {
	for _, c := range raw {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

type Amount struct{ cents int64 }

func NewAmount(cents int64) (Amount, error) {
	if cents <= 0 || cents > MaxMoney {
		return Amount{}, ErrInvalid
	}
	return Amount{cents: cents}, nil
}
func (amount Amount) Cents() int64 { return amount.cents }
func (amount Amount) Valid() bool  { return amount.cents > 0 }

func Description(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2000 {
		return "", ErrInvalid
	}
	return raw, nil
}
