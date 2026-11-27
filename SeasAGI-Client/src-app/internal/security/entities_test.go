package security

import (
	"strings"
	"testing"
)

func findEntity(entities []Entity, label string) (Entity, bool) {
	for _, e := range entities {
		if e.Label == label {
			return e, true
		}
	}
	return Entity{}, false
}

func TestDetectEntitiesCreditCardLuhn(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantHit bool
	}{
		{"valid visa", "pay with 4111111111111111 now", true},
		{"valid visa separated", "pay with 4111 1111 1111 1111 now", true},
		{"invalid luhn", "pay with 4111111111111112 now", false},
		{"all zeros fails luhn", "0000000000000000", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entities := DetectEntities(tt.input)
			hit, ok := findEntity(entities, LabelCreditCard)
			if ok != tt.wantHit {
				t.Fatalf("credit card hit = %v, want %v (entities=%+v)", ok, tt.wantHit, entities)
			}
			if !tt.wantHit {
				return
			}
			if got := tt.input[hit.Start:hit.End]; got != "4111111111111111" && got != "4111 1111 1111 1111" {
				t.Errorf("unexpected span content %q", got)
			}
			if hit.Replacement != "[CREDIT_CARD:****1111]" {
				t.Errorf("replacement = %q, want [CREDIT_CARD:****1111]", hit.Replacement)
			}
			if strings.Contains(hit.Replacement, "4111111111111111") {
				t.Errorf("replacement must not contain the full card number: %q", hit.Replacement)
			}
		})
	}
}

func TestDetectEntitiesCreditCardSpan(t *testing.T) {
	input := "card: 4111111111111111 ok"
	entities := DetectEntities(input)
	card, ok := findEntity(entities, LabelCreditCard)
	if !ok {
		t.Fatalf("expected credit card entity, got %+v", entities)
	}
	if card.Start != 6 || card.End != 22 {
		t.Errorf("span = [%d,%d), want [6,22)", card.Start, card.End)
	}
}

func TestDetectEntitiesPhoneCN(t *testing.T) {
	input := "call 13800138000 now"
	entities := DetectEntities(input)
	phone, ok := findEntity(entities, LabelPhoneCN)
	if !ok {
		t.Fatalf("expected phone entity, got %+v", entities)
	}
	if phone.Start != 5 || phone.End != 16 {
		t.Errorf("span = [%d,%d), want [5,16)", phone.Start, phone.End)
	}
	if phone.Replacement != "[PHONE:138****8000]" {
		t.Errorf("replacement = %q, want [PHONE:138****8000]", phone.Replacement)
	}
}

func TestDetectEntitiesPhoneCNRejectsInvalidPrefix(t *testing.T) {
	entities := DetectEntities("call 12800138000 now")
	if _, ok := findEntity(entities, LabelPhoneCN); ok {
		t.Fatalf("invalid mobile prefix must not match: %+v", entities)
	}
}

func TestDetectEntitiesIDCNChecksum(t *testing.T) {
	input := "id 11010519491231002X ok"
	entities := DetectEntities(input)
	id, ok := findEntity(entities, LabelIDCN)
	if !ok {
		t.Fatalf("expected id entity, got %+v", entities)
	}
	if id.Start != 3 || id.End != 21 {
		t.Errorf("span = [%d,%d), want [3,21)", id.Start, id.End)
	}
	if id.Replacement != "[ID:1101**********002X]" {
		t.Errorf("replacement = %q, want [ID:1101**********002X]", id.Replacement)
	}

	bad := DetectEntities("id 110105194912310021 ok")
	if _, ok := findEntity(bad, LabelIDCN); ok {
		t.Fatalf("id with wrong checksum must not match: %+v", bad)
	}
}

func TestDetectEntitiesMultipleSorted(t *testing.T) {
	input := "call 13800138000 or card 4111111111111111"
	entities := DetectEntities(input)
	if len(entities) != 2 {
		t.Fatalf("expected 2 entities, got %+v", entities)
	}
	if entities[0].Label != LabelPhoneCN || entities[1].Label != LabelCreditCard {
		t.Errorf("entities not in position order: %+v", entities)
	}
	if entities[0].Start >= entities[1].Start {
		t.Errorf("expected ascending spans: %+v", entities)
	}
}
