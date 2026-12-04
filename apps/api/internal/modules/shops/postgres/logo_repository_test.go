package postgres_test

import (
	"bytes"
	"context"
	"testing"

	"nava-agenda/internal/modules/shops"
	shopspostgres "nava-agenda/internal/modules/shops/postgres"
	"nava-agenda/internal/platform/database"
)

func cleanLogos(t *testing.T, db *database.DB, shops ...string) {
	t.Helper()
	t.Cleanup(func() {
		for _, s := range shops {
			_ = db.InTenantTx(context.Background(), database.BusinessID(s), func(ctx context.Context, q database.Queries) error {
				_, err := q.Exec(ctx, `DELETE FROM business_logo WHERE business_id = $1`, s)
				return err
			})
		}
	})
}

// El logo de un negocio no se ve, no se reemplaza ni se borra desde otro (RN-TEN-01):
// RLS y el filtro por business_id lo impiden con dos negocios reales.
func TestLogo_PutGetDeleteAreIsolatedBetweenBusinesses(t *testing.T) {
	db := setupTestDB(t)
	repo := shopspostgres.NewLogoRepository(db)
	cleanLogos(t, db, shopA, shopB)
	ctx := context.Background()

	if _, found, err := repo.Get(ctx, shopA); err != nil || found {
		t.Fatalf("sin logo: found=%v err=%v", found, err)
	}

	first, err := repo.Put(ctx, shopA, shops.Logo{ContentType: shops.LogoContentTypePNG, Data: []byte("uno")})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, found, _ := repo.Get(ctx, shopB); found {
		t.Fatal("el otro negocio no debe ver el logo de A")
	}

	second, err := repo.Put(ctx, shopA, shops.Logo{ContentType: shops.LogoContentTypeJPEG, Data: []byte("dos")})
	if err != nil {
		t.Fatalf("Put (reemplazo): %v", err)
	}
	if !second.After(first) {
		t.Fatalf("reemplazar debe renovar la versión: %v → %v", first, second)
	}
	got, found, err := repo.Get(ctx, shopA)
	if err != nil || !found || !bytes.Equal(got.Data, []byte("dos")) || got.ContentType != shops.LogoContentTypeJPEG {
		t.Fatalf("Get tras reemplazo = %+v found=%v err=%v", got, found, err)
	}

	if err := repo.Delete(ctx, shopB); err != nil {
		t.Fatalf("Delete de B: %v", err)
	}
	if _, found, _ := repo.Get(ctx, shopA); !found {
		t.Fatal("borrar desde B no debe quitar el logo de A")
	}
	if err := repo.Delete(ctx, shopA); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := repo.Delete(ctx, shopA); err != nil {
		t.Fatalf("Delete es idempotente: %v", err)
	}
	if _, found, _ := repo.Get(ctx, shopA); found {
		t.Fatal("tras Delete no debe quedar logo")
	}
}

// La base es la última defensa: un tipo o tamaño fuera de la lista no entra aunque el
// servicio se lo salte.
func TestLogo_DatabaseRejectsInvalidRows(t *testing.T) {
	db := setupTestDB(t)
	repo := shopspostgres.NewLogoRepository(db)
	cleanLogos(t, db, shopA)
	ctx := context.Background()

	if _, err := repo.Put(ctx, shopA, shops.Logo{ContentType: "image/svg+xml", Data: []byte("x")}); err == nil {
		t.Fatal("image/svg+xml debe rechazarse")
	}
	if _, err := repo.Put(ctx, shopA, shops.Logo{ContentType: shops.LogoContentTypePNG, Data: make([]byte, shops.MaxLogoBytes+1)}); err == nil {
		t.Fatal("más de 512 KiB debe rechazarse")
	}
}
