package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMigrationCatalogMatchesOnlyReleasedBundle(test *testing.T) {
	const source = "../../../../schemas/db/migrations"
	manifest, err := migrationManifest(context.Background(), source)
	if err != nil {
		test.Fatal(err)
	}
	if len(manifest) != 216 {
		test.Fatal("released source catalog must contain all 216 SQL files", len(manifest))
	}
	if err := verifyMigrationCatalog(manifest); err != nil {
		test.Fatal("complete source catalog does not match the compiled release digest", err)
	}
	if err := verifyMigrationCatalog(manifest[:215]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without who shows what is not pushed was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:214]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the trials was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:213]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the names of deleted spaces was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:212]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the end of deleted audit logs was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:211]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without how reading the GitHub teams goes was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:210]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without who left an organization of GitHub teams was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:209]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the plans deletions paused was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:208]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the packs of the session search was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:206]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the archive of deletions was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:205]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without what groups give access to was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:204]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without identity provider groups was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:203]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the computer name setting was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:202]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle that counts public repositories in their space was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:201]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the held work link rule was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:200]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without document change stamps was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:199]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without enterprise retention was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:198]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without SCIM provisioning was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:197]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without enterprise IP allowlists was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:196]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without enterprise access policies was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:195]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without moved document bodies was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:193]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the kept documents left out of storage was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:192]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle that keeps the v2 read index was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:191]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without audit sinks was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:190]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without custom contracts was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:189]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the storage grace and the space index was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:188]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without upload tokens was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:187]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the collector wait was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:186]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle that keeps Basic off repositories was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:185]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without setting change requests was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:183]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the kept replaced session reports was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:177]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle that holds Pro to 100 GiB was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:176]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle that leaves repositories without a space was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:175]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without repository transfer requests was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:172]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without billing was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:171]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the session usage was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:170]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle that still holds the captures was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:169]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle without the collector tables was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:168]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the bundle that still holds the capture tables was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:155]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-parser release bundle was accepted for Stage checkpoint readers", err)
	}
	if err := verifyMigrationCatalog(manifest[:158]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-delete-accounting release bundle was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:159]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-insert-accounting release bundle was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:160]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-anchored-session release bundle was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:161]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-branch-ledger release bundle was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:162]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-notes release bundle was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:163]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-remote-git release bundle was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:164]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-publication release bundle was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:165]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-summary release bundle was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:166]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("pre-archive release bundle was accepted for the current image", err)
	}
	if err := verifyMigrationCatalog(manifest[:167]); !errors.Is(err, ErrSchemaMismatch) {
		test.Fatal("the session archive release bundle was accepted for the current image", err)
	}
	for _, mutation := range []string{"altered", "incomplete", "extra", "renamed"} {
		test.Run(mutation, func(test *testing.T) {
			directory := test.TempDir()
			for _, migration := range manifest {
				if mutation == "incomplete" && migration.name == manifest[len(manifest)-1].name {
					continue
				}
				contents, err := os.ReadFile(filepath.Join(source, migration.name))
				if err != nil {
					test.Fatal(err)
				}
				name := migration.name
				if migration.name == manifest[0].name {
					if mutation == "altered" {
						contents = append(contents, []byte("\nSELECT 1;\n")...)
					} else if mutation == "renamed" {
						name = "0000_renamed.sql"
					}
				}
				if err := os.WriteFile(filepath.Join(directory, name), contents, 0600); err != nil {
					test.Fatal(err)
				}
			}
			if mutation == "extra" {
				if err := os.WriteFile(filepath.Join(directory, "9999_extra.sql"), []byte("SELECT 1;\n"), 0600); err != nil {
					test.Fatal(err)
				}
			}
			bundle, err := migrationManifest(context.Background(), directory)
			if err != nil {
				test.Fatal(err)
			}
			if err := verifyMigrationCatalog(bundle); !errors.Is(err, ErrSchemaMismatch) || !strings.Contains(err.Error(), "image") || !strings.Contains(err.Error(), "bundle") {
				test.Fatal("different bundle did not fail with an actionable image/bundle mismatch", err)
			}
		})
	}
}

func TestRuntimeStoreExposesVerificationWithoutMigrationApply(test *testing.T) {
	capabilities := reflect.TypeOf((*Store)(nil)).Elem()
	if _, present := capabilities.MethodByName("VerifyMigrations"); !present {
		test.Fatal("runtime store lost schema verification")
	}
	for _, method := range []string{"ApplyMigrations", "ApplyPublicMigrations"} {
		if _, present := capabilities.MethodByName(method); present {
			test.Fatal("runtime store exposes schema application", method)
		}
	}
}
