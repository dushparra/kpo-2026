package value_test

import (
	"math"
	"strings"
	"testing"

	"github.com/dushparra/kpo-2026/hw4/internal/value"
)

func TestUserIDParsesEntireUint64Range(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"1", "001", "18446744073709551615"} {
		id, err := value.ParseUserID(input)
		if err != nil || !id.Valid() {
			t.Fatalf("%q: %v", input, err)
		}
	}
	id, _ := value.ParseUserID("001")
	if id.String() != "1" {
		t.Fatal("ID is not canonical")
	}
	for _, input := range []string{"", "0", "-1", "+1", "1.5", " 1", "1 ", "18446744073709551616"} {
		if _, err := value.ParseUserID(input); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
	if (value.UserID{}).Valid() {
		t.Fatal("zero ID")
	}
}
func TestMoneyRejectsZeroNegativeAndOverflow(t *testing.T) {
	t.Parallel()
	for _, n := range []int64{1, value.MaxMoney} {
		amount, err := value.NewAmount(n)
		if err != nil || amount.Cents() != n || !amount.Valid() {
			t.Fatalf("%d: %v", n, err)
		}
	}
	for _, n := range []int64{0, -1, value.MaxMoney + 1, math.MaxInt64} {
		if _, err := value.NewAmount(n); err == nil {
			t.Fatalf("accepted %d", n)
		}
	}
	if (value.Amount{}).Valid() {
		t.Fatal("zero amount")
	}
}
func TestIdentifiersAndDescriptions(t *testing.T) {
	t.Parallel()
	generated := value.NewID()
	id, err := value.ParseID(generated.String())
	if err != nil || id != generated || !id.Valid() {
		t.Fatal("ID round trip", err)
	}
	for _, raw := range []string{"", strings.Repeat("a", 25), strings.Repeat("!", 26)} {
		if _, err := value.ParseID(raw); err == nil {
			t.Fatal("accepted ID", raw)
		}
	}
	if (value.ID{}).Valid() {
		t.Fatal("zero ID")
	}
	for _, raw := range []string{"key-1_ABC", strings.Repeat("a", 128)} {
		key, err := value.ParseKey(raw)
		if err != nil || key.String() != raw {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{"", strings.Repeat("a", 129), "hello world", "\n", "ключ"} {
		if _, err := value.ParseKey(raw); err == nil {
			t.Fatal("accepted key", raw)
		}
	}
	text, err := value.Description("  Тетрадь  ")
	if err != nil || text != "Тетрадь" {
		t.Fatal(text, err)
	}
	for _, raw := range []string{" \t", strings.Repeat("a", 2001)} {
		if _, err := value.Description(raw); err == nil {
			t.Fatal("accepted description")
		}
	}
}
