//go:build postgres

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/objectstore"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// memoryProbe keeps bodies in a map and can be told to fail one call.
type memoryProbe struct {
	bodies     map[domain.ContentHash][]byte
	properties objectstore.S3Properties
	failOn     string
	calls      []string
}

func (probe *memoryProbe) call(name string) error {
	probe.calls = append(probe.calls, name)
	if probe.failOn == name {
		return &objectstore.S3Error{Operation: name, Status: 403, Code: "AccessDenied"}
	}
	return nil
}

func (probe *memoryProbe) ObjectKey(hash domain.ContentHash) (string, error) {
	return "documents/v1/chunk/" + string(hash)[7:9] + "/" + string(hash)[7:], nil
}

func (probe *memoryProbe) WriteDocumentBody(_ context.Context, hash domain.ContentHash, stored []byte) (domain.DocumentBodyRef, error) {
	if err := probe.call("put"); err != nil {
		return domain.DocumentBodyRef{}, err
	}
	if existing, found := probe.bodies[hash]; found {
		return domain.NewDocumentBodyRef(hash, existing)
	}
	probe.bodies[hash] = append([]byte(nil), stored...)
	return domain.NewDocumentBodyRef(hash, stored)
}

func (probe *memoryProbe) StatDocumentBody(_ context.Context, hash domain.ContentHash) (domain.DocumentBodyRef, error) {
	if err := probe.call("head"); err != nil {
		return domain.DocumentBodyRef{}, err
	}
	body, found := probe.bodies[hash]
	if !found {
		return domain.DocumentBodyRef{}, domain.ErrNotFound
	}
	return domain.NewDocumentBodyRef(hash, body)
}

func (probe *memoryProbe) ReadDocumentBody(_ context.Context, ref domain.DocumentBodyRef, _ int64) ([]byte, error) {
	if err := probe.call("get"); err != nil {
		return nil, err
	}
	body, found := probe.bodies[ref.Hash]
	if !found {
		return nil, domain.ErrNotFound
	}
	return body, ref.Check(body)
}

func (probe *memoryProbe) DeleteDocumentBody(_ context.Context, hash domain.ContentHash) error {
	if err := probe.call("delete"); err != nil {
		return err
	}
	delete(probe.bodies, hash)
	return nil
}

func (probe *memoryProbe) Properties(context.Context, domain.ContentHash) (objectstore.S3Properties, error) {
	if err := probe.call("properties"); err != nil {
		return objectstore.S3Properties{}, err
	}
	return probe.properties, nil
}

func checkLines(test *testing.T, output string) []documentStorageStep {
	test.Helper()
	var steps []documentStorageStep
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		var step documentStorageStep
		if err := json.Unmarshal([]byte(line), &step); err != nil {
			test.Fatalf("line %q: %v", line, err)
		}
		steps = append(steps, step)
	}
	return steps
}

func TestDocumentStorageCheckRunsEveryStepAndLeavesNothing(test *testing.T) {
	probe := &memoryProbe{bodies: map[domain.ContentHash][]byte{},
		properties: objectstore.S3Properties{StorageClass: "INTELLIGENT_TIERING", Encryption: "AES256", Versioned: true}}
	var out bytes.Buffer
	if err := checkDocumentStorage(context.Background(), probe, strings.NewReader(strings.Repeat("r", 4096)), &out); err != nil {
		test.Fatal(err)
	}
	steps := checkLines(test, out.String())
	var names []string
	for _, step := range steps {
		if !step.OK || step.Error != "" || step.Warning != "" {
			test.Fatalf("step %+v did not pass cleanly", step)
		}
		names = append(names, step.Step)
	}
	if strings.Join(names, ",") != "write,stat,read,write-again,properties,delete,gone" {
		test.Fatalf("steps %v", names)
	}
	if !strings.HasPrefix(steps[0].Key, "documents/v1/chunk/") || steps[4].Properties == nil || steps[4].Properties.StorageClass != "INTELLIGENT_TIERING" {
		test.Fatalf("the output does not say where the probe went or what the bucket did: %+v", steps)
	}
	if len(probe.bodies) != 0 {
		test.Fatal("the probe was left in the bucket")
	}
}

func TestDocumentStorageCheckStopsAtTheFirstFailureAndCleansUp(test *testing.T) {
	for _, failing := range []string{"get", "properties", "delete"} {
		probe := &memoryProbe{bodies: map[domain.ContentHash][]byte{}, failOn: failing}
		var out bytes.Buffer
		err := checkDocumentStorage(context.Background(), probe, strings.NewReader(strings.Repeat("r", 4096)), &out)
		var refusal *objectstore.S3Error
		if !errors.As(err, &refusal) || refusal.Code != "AccessDenied" {
			test.Fatalf("%s: %v", failing, err)
		}
		steps := checkLines(test, out.String())
		last := steps[len(steps)-1]
		if last.OK || !strings.Contains(last.Error, "AccessDenied") {
			test.Fatalf("%s: the failing step was not reported: %+v", failing, last)
		}
		if failing != "delete" && len(probe.bodies) != 0 {
			test.Fatalf("%s: the probe was left behind", failing)
		}
	}
	probe := &memoryProbe{bodies: map[domain.ContentHash][]byte{},
		properties: objectstore.S3Properties{StorageClass: "STANDARD", Encryption: "AES256", Versioned: true}}
	var out bytes.Buffer
	if err := checkDocumentStorage(context.Background(), probe, strings.NewReader(strings.Repeat("r", 4096)), &out); err != nil {
		test.Fatal(err)
	}
	if steps := checkLines(test, out.String()); steps[4].Warning == "" {
		test.Fatal("a probe outside INTELLIGENT_TIERING was not warned about")
	}
}

func TestDocumentStorageCheckRefusesArgumentsAndWrongSettings(test *testing.T) {
	var out, errOut bytes.Buffer
	if err := runDocumentStorageCheck(context.Background(), []string{"--apply"}, &out, &errOut); err == nil {
		test.Fatal("an unknown argument was taken")
	}
	test.Setenv(objectstore.EnvBucket, "")
	if err := runDocumentStorageCheck(context.Background(), nil, &out, &errOut); err == nil || !strings.Contains(err.Error(), objectstore.EnvBucket) {
		test.Fatal("a missing bucket was not named", err)
	}
	if err := runDocumentStorageCheck(context.Background(), []string{"--help"}, &out, &errOut); err != nil || !strings.Contains(out.String(), "usage: cxt-admin document-storage-check") {
		test.Fatal("help was not printed", err)
	}
}
