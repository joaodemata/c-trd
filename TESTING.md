# Unit tests

Unit tests run without internet access: `go test ./...` must pass on any freshly cloned machine.
Tests that need MongoDB start their own temporary server and are skipped when MongoDB is not
installed (see [Tests with MongoDB](#tests-with-mongodb)).

```bash
go test ./...                                          # all tests
go test ./tests/providers/ -run TestExecuteRequest -v  # one test, verbose
go test -coverpkg=./... -coverprofile=cover.out ./tests/... && go tool cover -func=cover.out   # coverage
go test -race ./...                                    # race detector (needs CGO/gcc)
```

Since the tests live in a different folder than the code, plain `-cover` only measures the test
packages themselves. Use `-coverpkg=./...` to measure the project code.

## Layout

All tests live under `tests/`, mirroring the project packages:

```
tests/
  testutil/                 shared helpers (testutil.go and mongo.go are the only non-test files)
  common/                   error_handler_test.go, format_validator_test.go, ...
  cronjobs/                 check_conditions_test.go
  models/                   opportunities_model_test.go
  providers/                alpha_vantage_test.go, provider_http_handler_test.go, ...
    testdata/               real provider responses (JSON)
  services/                 operation_service_test.go
    testdata/               Google Trends CSV exports
  tracking_codes_test.go    fails if a tracking code is repeated anywhere in the project
```

- One test file per source file, named after it: `providers/alpha_vantage.go` →
  `tests/providers/alpha_vantage_test.go`.
- Test packages are named `<package>_test` (`providers_test`, `common_test`, ...).
- **Tests only use the exported API.** A test in another folder is another Go package, so it cannot
  call unexported functions. Test private logic through the exported function that uses it (for
  example `validateHost` is tested through `providers.ExecuteRequest`). Only export something when
  there is no exported entry point that reaches it without MongoDB, as was done with
  `cronjobs.EvaluateCondition`, `cronjobs.NewConditionStatus` and `cronjobs.ConditionInterval`.
- Input files go in `testdata/` next to the test and are read with
  `testutil.ReadFixture(t, "file.json")`. Go ignores `testdata` folders when building.

## Writing a test

1. **Table of cases + `t.Run`**: a slice of structs with `name`, the input and the expected result.
   Adding a case is adding one line, and the name shows up in the report when it fails.
2. **`t.Parallel()`** in the test and in every subtest, unless it touches global state
   (`t.Setenv`, `providers.FunctionRegistry`, `http.DefaultTransport`). In that case keep it
   sequential and say why in a comment.
3. **Assert errors by tracking code**, not by message. The code points to the exact place that
   failed:

   ```go
   _, err := providers.ExecuteRequest(ctx, config, credentials)
   testutil.RequireTrackingCode(t, err, "PRHTTPE013")
   ```

   For the success path use `testutil.RequireEmptyError(t, err)`, which also fails if a function
   returns `nil` instead of `cmm.NewEmptyErrorHandler()`.
4. **Failure messages that explain**: `t.Errorf("status = %d, want %d", got, want)`.
5. **No real network**: external APIs are faked with `httptest.NewServer` (or `httptest.NewTLSServer`
   for authenticated requests). Middlewares are tested with `httptest.NewRecorder` and
   `testutil.NextSpy`, which records whether the next handler was called and with which request.
6. **Temporary files** with `t.TempDir()` (removed automatically) and environment variables with
   `t.Setenv` (restored automatically).

Minimal example:

```go
package providers_test

func TestMyCallback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
		want bool
	}{
		{"high ratio", `{"ratio":"1.5"}`, true},
		{"neutral ratio", `{"ratio":"0.8"}`, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := providers.MyCallback([]byte(tt.body))

			testutil.RequireEmptyError(t, err)
			if got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
```

## What is unit tested and what is not

| Layer | Unit tests | How |
| --- | --- | --- |
| `providers/` callbacks | Yes | Fixtures in `testdata/` with real provider responses |
| `providers/` HTTP requests | Yes | `httptest` servers: retries, redirects, size limit, auth and secret redaction |
| `common/` middlewares and validators | Yes | `httptest.NewRecorder` + `testutil.NextSpy` |
| `cronjobs/` decisions and evaluation | Yes | Test callbacks registered with `registerCallback` |
| `models/` constructors | Yes | Directly |
| `services/` pure logic (parsers, files) | Yes | Directly, `t.TempDir()` for files |
| `data_validates/` paths that fail before querying MongoDB (Authorization header without token) | Yes | `httptest.NewRecorder` + `testutil.NextSpy` |
| `services/` Mongo queries and transactions | Yes | Temporary MongoDB, see below |
| `data_validates/`, `controllers/` against the database | Not yet | Temporary MongoDB, see below |

Mongo queries are not faked with mocks: a mock of the driver proves that the expected query was
written, not that the query does the right thing. They run against a real, temporary MongoDB.

## Tests with MongoDB

The package's `TestMain` calls `testutil.RunWithMongo`. Before the tests it starts a `mongod` with a
temporary folder and a free port, as a one-node replica set (`rs0`), because transactions don't work
on a standalone server. It connects `cmm.Database`, `cmm.AppConfig` and every collection of
`models.RegistryList`. After the tests it stops the server and deletes its data. Each test package
gets its own server, so packages don't share data.

```go
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithMongo(m))
}
```

- **Finding the server**, in this order: `JM_CTRD_TEST_MONGOD` (path to `mongod`), `mongod` on the
  PATH, the Windows installs in `C:\Program Files\MongoDB\Server\<version>\bin` (newest version),
  and last Docker with `mongo:8.0`, the production image. If none is found the tests that need
  MongoDB are skipped and the rest run, so the Docker image build (`go test ./...` in the
  Dockerfile) still passes. `JM_CTRD_TEST_MONGO=off` skips them on purpose.
- **Interrupted runs** (Ctrl+C, panic) leave the server running; the next run stops and deletes
  servers whose test process no longer exists.
- **Every test starts with `testutil.RequireMongo(t)`**: it skips the test without MongoDB and empties
  every collection (indexes are kept). A table test calls it once at the top, or in each subtest if
  every case needs an empty database.
- **No `t.Parallel()`** in tests that use MongoDB: they share the database.
- **Data**: insert it with `testutil.InsertDocuments(t, models.XModel, docs...)` and catalogs with
  `testutil.InsertCatalogs(t, cmm.CatalogTypeX, cmm.SomeStatus, ...)`, which uses the same fixed ids
  as `common/constants.go` and the `scripts/`. Read back with `testutil.FindByID[T](t, collection, id)`
  and `testutil.CountDocuments(t, collection, filter)`, or with the collection and
  `testutil.MongoContext(t)` for other queries.
- **Indexes** from `scripts/ensure_indexes.js` are not created. A test that depends on one (a unique index that
  makes an insert fail) creates it with `testutil.CreateIndex(t, collection, index)`, which drops it
  when the test ends so the other tests of the package don't see it.
- **Rollbacks**: for a service with a transaction, also test the failure path and assert that the
  writes done before the failing step were undone.
- **Naming**: the test name ends in `_Mongo` (`TestExpireOpportunitiesService_Mongo`), so
  `go test ./tests/services/ -run _Mongo -v` runs only those.
- Nothing under `tests/` is compiled into the production binaries.

## When to add tests

- **New callback**: save a real provider response in `testdata/` and cover the exact threshold, both
  sides of it and the provider's error messages.
- **Bug fix**: first a test that reproduces the bug and fails, then the fix.
- **New tracking code**: add the case that produces it (with `testutil.RequireMongo` if it needs the database).
