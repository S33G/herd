package state_test

import "testing"

func TestAutoRecords(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	key := "branch_created|/code/r|feat/x"
	if known, err := db.AutoKnown(ctx, key); err != nil || known {
		t.Fatalf("fresh key known = %v, %v", known, err)
	}
	if err := db.AddAutoRecord(ctx, key, "item1", t0); err != nil {
		t.Fatal(err)
	}
	if known, _ := db.AutoKnown(ctx, key); !known {
		t.Fatal("recorded key isn't known")
	}
	// Dismissing by item keeps the key, so it is never recorded again.
	if ok, err := db.DismissAutoRecord(ctx, "item1", t0); err != nil || !ok {
		t.Fatalf("dismiss = %v, %v", ok, err)
	}
	if known, _ := db.AutoKnown(ctx, key); !known {
		t.Fatal("dismissed key forgotten")
	}
	if ok, _ := db.DismissAutoRecord(ctx, "nope", t0); ok {
		t.Fatal("dismissed an unknown item")
	}
	if n, _ := db.AutoDismissals(ctx); n != 1 {
		t.Fatalf("dismissals = %d", n)
	}
}
