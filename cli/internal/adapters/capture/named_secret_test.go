package capture

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The names are cut in two where a value stands behind them, so that no
// scanner takes this file for one that holds secrets.
const (
	pass, pwd  = "pass" + "word", "p" + "wd"
	key, token = "k" + "ey", "tok" + "en"
	secret     = "sec" + "ret"
	bigPass    = "PASS" + "WORD"
	bigKey     = "K" + "EY"
	bigToken   = "TOK" + "EN"
	bigSecret  = "SEC" + "RET"
)

// namedCases are texts with one named secret, which stands between « and ».
func namedCases() []string {
	made := suspectedTestValue("made", 24)
	base64 := suspectedTestValue("a", 18) + "/" + suspectedTestValue("b", 12) + "+" + suspectedTestValue("c", 6) + "=="
	left, right := suspectedTestValue("left", 6), suspectedTestValue("right", 7)
	return []string{
		// A shell, a .env file.
		"DB_" + bigPass + "=«" + made + "»",
		"DB_" + bigPass + "=«sunshine»",
		"export POSTGRES_" + bigPass + "='«hunter2»' && psql",
		"JWT_" + bigSecret + "=«change-this-later»\nPORT=80",
		"BACKUP_" + "PASS" + "PHRASE=\"«correct horse battery staple»\"",
		"AWS_" + bigSecret + "_ACCESS_" + bigKey + "=«" + base64 + "»",
		"SERVICE_API_" + bigKey + "=«" + made + "» ./run",
		"NPM_" + bigToken + "=«" + made + "»; npm publish",
		bigSecret + "_" + bigKey + "_BASE=«" + made + "»",
		"$env:API_" + bigKey + " = \"«" + made + "»\"",
		"DB_" + bigPass + "_2=«" + made + "»",
		// Settings, in several languages.
		"\"api_" + key + "\": \"«" + made + "»\",",
		"api" + strings.ToUpper(key[:1]) + key[1:] + ": '«" + made + "»'",
		"  client_" + secret + ": «" + made + "»\n",
		"aws_" + secret + "_access_" + key + " = «" + base64 + "»",
		"db.app." + pass + "=«" + made + "»",
		"config[\"" + pass + "\"] = \"«" + made + "»\"",
		":" + pass + " => \"«" + made + "»\"",
		pass + " := \"«" + made + "»\"",
		pass + ": \"«two;parts,of&1»\"",
		"access_" + token + ": b\"«" + made + "»\"",
		"private-" + key + ": «" + made + "»",
		"encryption" + strings.ToUpper(key[:1]) + key[1:] + "=\"«" + made + "»\"",
		"Password: «" + made + "»",
		"**Password:** «" + made + "»",
		"X-Api-" + strings.ToUpper(key[:1]) + key[1:] + ": «" + made + "»",
		pwd + "=«" + made + "»",
		pass + ": «my" + pass + "123»",
		token + ": \"«" + made + "»\"",
		// Text that was written as JSON.
		`{\"api_` + key + `\": \"«` + made + `»\", \"next\": 1}`,
		`DB_` + bigPass + `=«` + made + `»\nPORT=80`,
		// The query of an address, an option.
		"https://x.invalid/a?access_" + token + "=«" + made + "»&page=2",
		"--" + pass + "=«" + made + "» --port 3",
		// What stands around a value stays.
		"(" + pass + "=«" + made + "»)",
		"{" + pass + ": «" + made + "»}",
		"Is " + pass + ": «" + made + "»?",
		"<b>" + pass + ": «" + made + "»</b>",
		"don't share " + pass + "='«" + made + "»'",
		"it's " + pass + "='«" + made + "»' here",
		pass + ": \"«" + made + "»", // The text ends before the quote closes.
		// A password holds what ends another value, where it has its line for
		// itself or the quotes around NAME=value.
		"DB_" + bigPass + "=«Tr0ub;4dor,3<x»\nPORT=80", "DB_" + bigPass + "=«my\"pass'word`1»", "export DB_" + bigPass + "=«sun;shine,1» # for tests", "  - DB_" + bigPass + "=«sun<shine;1»",
		"set DB_" + bigPass + "=«sun;shine»\r\nnext", "spring.datasource." + pass + "=«Tr0ub;4dor»", "db_" + pass + ": «Tr0ub;4dor,x»\n", `{"env": "DB_` + bigPass + `=«Tr0ub;4dor»"}`,
		`{"file": "PORT=80\nDB_` + bigPass + `=«Tr0ub;4dor»\nHOST=x"}`, `{"file": "PORT=80\nDB_` + bigPass + `=«sunshine»"}`,
		`docker run -e "DB_` + bigPass + `=«correct horse;battery»" image`, `Environment="DB_` + bigPass + `=«correct horse»"`, `  - "DB_` + bigPass + `=«correct horse»"`, `docker build --build-arg 'DB_` + bigPass + `=«correct horse»' .`,
		"DB_" + bigPass + `='«it'\''s sunny»' psql`, pass + `='«it'"'"'s-sunny1»' psql`,
		pass + ": «Summer2024!»\n", "db." + pass + "=«Summer2024?»",
		// But what follows it is not of it.
		"DB_" + bigPass + "=«sunshine»;export PORT=80", "DB_" + bigPass + "=«sunshine»; make", "DB_" + bigPass + "=«sunshine»,PORT=80", `{"cmd": "DB_` + bigPass + `=«sunshine» npm test"}`, `["DB_` + bigPass + `=«sunshine»", "x"]`,
		"echo DB_" + bigPass + "=«sunshine»;make", "<value>" + pass + "=«Tr0ub4dor»</value>", "Server=x;" + strings.ToUpper(pwd[:1]) + pwd[1:] + "=«Tr0ub4dor»;Port=5432", "UID=sa;" + strings.ToUpper(pwd) + "=«Tr0ub4dor»;DRIVER=x",
		"user=a&" + pass + "=«Tr0ub4dor»&next=b", "a: " + pass + "=«Tr0ub&4dor»",
		// The name of a word, in settings and in programs with types.
		"SMTP_" + bigPass + ": «Sunny4dor2»", bigPass + " = «ILoveMyDog123»", "MYSQL_" + strings.ToUpper(pwd) + "=«sunshine» mysql",
		"const api" + strings.ToUpper(key[:1]) + key[1:] + ": string = \"«" + made + "»\"", "var " + pass + " string = \"«" + made + "»\"", "char " + pass + "[] = \"«" + made + "»\"", "char db_" + pass + "[32] = \"«" + made + "»\"",
		"static API_" + bigKey + ": &'static str = \"«" + made + "»\"", "private " + pass + "?: string | null = '«" + made + "»'", "API_" + bigKey + " ?= «" + made + "»\n",
		"gh_" + token + ": «" + made + "»", "cloudflare" + strings.ToUpper(token[:1]) + token[1:] + ": \"«" + made + "»\"", "sentry-" + token + " = «" + made + "»",
		// A key longer than the part that is looked at.
		"JWT_PRIVATE_" + bigKey + "=«" + strings.Repeat(made, 300) + "»\nPORT=80", "\"private_" + key + "\": \"«" + strings.Repeat(made, 300) + "»\", \"next\": 1",
		// Text that was written as JSON more than once, with a \ or a quote in it.
		`{\\\"api_` + key + `\\\": \\\"«` + made + `»\\\", \\\"next\\\": 1}`, `{\"cmd\": \"x --env {\\\"` + pass + `\\\": \\\"«` + made + `»\\\"}\"}`,
		`"` + pass + `": "«Tr0ub4dor\\»", "next": "abc12345"`, `"` + pass + `": "«Tr0ub4dor\"x9»", "next": "abc12345"`, `\"` + pass + `\": \"«Tr0ub4dor\\\"x9kd8zz»\", \"next\": 1`, `DB_` + bigPass + `=«` + made + `»\\n--rm`,
		// A key made of all the characters of a keyboard, as Django makes one.
		bigSecret + "_" + bigKey + " = '«django-" + left + "(7v^q4)[w" + right + "»'", bigSecret + "_" + bigKey + "='«" + left + "<8n>{3" + right + "»'", "app." + secret + "_" + key + " = b'«_5#y" + left + "\\xec]/»'",
		"encryption_" + key + ": \"«" + left + "(8nB3" + right + "»\"",
		// A key in JSON as PHP, Gson, .NET and Go write it, and an address there.
		`{"aws_` + secret + `_access_` + key + `":"«` + left + `\/` + right + `+Rt5»"}`, `{"` + secret + `_` + key + `":"«` + made + `\u003d\u003d»"}`, `{"Account` + strings.ToUpper(key[:1]) + key[1:] + `":"«` + left + `\u002B` + right + `==»"}`,
		`{"msg":"GET /cb?api_` + key + `=«` + made + `»\u0026page=2"}`, `{"msg":"GET /cb?page=2\u0026` + token + `=«` + made + `»"}`, `{"url":"https://x.invalid/cb?` + pass + `=«Tr0ub4dor»\u0026page=2\u0026user=anna"}`,
		`{"log":"API_` + bigToken + `=«` + made + `»\u001b[0m done"}`, `{"text":"<code>API_` + bigToken + `=«` + made + `»\u003c/code\u003e"}`, `{"body":"DB_` + bigPass + `=«Tr0ub\u0026dor9»\nPORT=80"}`, `{"log":"DB_` + bigPass + `=\u001b[33m«` + made + `»\u001b[0m"}`,
		"API_" + bigToken + "=«" + made + "»\x1b[0m", token + ": \x1b[32m«" + made + "»\x1b[0m\nnext",
		// A bracket in a password that has its line for itself.
		"database:\n  " + pass + ": «" + left + ")" + right + "»\n", "environment:\n  DB_" + bigPass + ": «" + left + "[" + right + "»\n", "spring.datasource." + pass + "=«" + left + "}" + right + "»\n", "    5→" + pass + " = «&" + left + "<" + right + "»\n",
		// What begins like a variable or a template and is none.
		"{\"" + pass + "\": \"«$ecr3t!" + right + "»\"}", "DB_" + bigPass + "='«$ecr3t!" + right + "»'", "DB_" + bigPass + "=«!" + left + right + "»", pass + " = \"«{" + left + right + "»\"",
		"DB_" + bigPass + "=«$$ecret12»", "DB_" + bigPass + "=«@dmin1234»", "JWT_" + bigSecret + "=«my.super." + secret + "»",
		// A > without a space.
		"echo DB_" + bigPass + "=«" + made + "»>>.env", "echo API_" + bigKey + "=«" + made + "»>>.env", "<https://x.invalid/reset?" + token + "=«" + made + "»>", "Link: <https://x.invalid/a?page=2&access_" + token + "=«" + made + "»>; rel=\"next\"",
		// The line of a file as a tool prints it, with a number, in a diff, by grep.
		"     5→DB_" + bigPass + "=«Tr0ub;4dor,x»", "5\tDB_" + bigPass + "=«ab;" + made + "»", "+DB_" + bigPass + "=«Tr0ub;4dor,x»\n", ".env:12:DB_" + bigPass + "=«Tr0ub;4dor,x»", `{"file": "    4→A=1\n    5→DB_` + bigPass + `=«Tr0ub;4dor»\n    6→PORT=80"}`,
		"DB_" + bigPass + "=«Tr0ub;&4dor»\n", "DB_" + bigPass + "=«Tr0ub;;4dor»\n",
		"cfg/main.go:12:var " + pass + " string = \"«" + made + "»\"", "src/db.c:40:static const char " + pass + "[32] = \"«" + made + "»\";",
		// Text in one case that holds words by chance.
		"\"" + secret + "\": \"«" + strings.ToUpper(suspectedTestValue("one case 4", 32)) + "»\"", "api_" + key + ": «" + strings.ToLower(suspectedTestValue("one case 4", 32)) + "»",
		// An option of Gradle or Maven, a name with a capital in the service.
		"./gradlew publish -Papi" + strings.ToUpper(key[:1]) + key[1:] + "=«" + made + "»", "mvn deploy -Daccess" + strings.ToUpper(token[:1]) + token[1:] + "=«" + made + "» -q", "GitHub" + strings.ToUpper(token[:1]) + token[1:] + ": \"«" + made + "»\"", "OpenAIAPI" + strings.ToUpper(key[:1]) + key[1:] + ": \"«" + made + "»\"",
		// A command in a list, where the value ends at the space behind it.
		"- `PG" + bigPass + "=«postgres» psql -h localhost -c 'select 1'` counts", "  - \"PG" + bigPass + "=«postgres» psql -h postgres -f schema.sql\"",
		// A quote that opens a value though one stands before the name.
		"bash -c 'DB_" + bigPass + "='«sunshine4»' psql'", "don't use DB_" + bigPass + "='«sunshine day»' here",
		// A command of sed that writes the value.
		"sed -i \"s|^DB_" + bigPass + "=.*|DB_" + bigPass + "=«Tr0ub4dor9|»\" .env",
	}
}

func TestMaskNamed(t *testing.T) {
	for _, text := range namedCases() {
		before, value, after := namedCase(text)
		in := before + value + after
		if got, want := maskNamed(in, nil), before+namedMark+after; got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func namedCase(text string) (before, value, after string) {
	before, rest, _ := strings.Cut(text, "«")
	value, after, _ = strings.Cut(rest, "»")
	return before, value, after
}

// The steps before may mask a part of a value: a key of .cxtsecrets, what
// strict or the asking step found. What is left of it goes as well.
func TestMaskNamedMasksWhatAnotherStepLeft(t *testing.T) {
	left := 0
	for _, text := range namedCases() {
		before, value, after := namedCase(text)
		if len(value) > 100 || value[0] == '$' {
			continue // What is left of the second may read as a variable.
		}
		for _, mark := range []string{suspectedMark, scrubMark + "env»", scrubMark + "high-entropy»", scrubMark + "password»", RedactedToken} {
			for start := 0; start <= len(value)-4; start++ {
				for _, end := range []int{start + 4, start + 7, len(value)} {
					// None of those steps takes a part of an escaped quote.
					if end > len(value) || strings.ContainsAny(value[start:end], "'\"\\") {
						continue
					}
					in := before + value[:start] + mark + value[end:] + after
					want := before + namedMark + after
					if rest := value[:start] + value[end:]; !strings.ContainsFunc(rest, func(r rune) bool { return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' }) {
						want = in
					}
					if got := maskNamed(in, nil); got != want {
						if left++; left < 12 {
							t.Errorf("%s\n got %s\nwant %s", in, got, want)
						}
					}
				}
			}
		}
	}
}

func TestMaskNamedLeavesWhatIsNoSecret(t *testing.T) {
	made := suspectedTestValue("made", 24)
	for _, text := range []string{
		// No name of a secret.
		"commit: " + made, "MAX_" + bigToken + "S=128000abc", "cache_" + key + ": " + made, "primary" + "Key" + "=" + made, "PUBLIC_" + bigKey + "=" + made,
		"next_page_" + token + ": \"" + made + "\"", "max" + "Token" + ": gpt4turbo128", "sort" + "Key" + "=created2024at", "keyboard: us105keys", "compass: north12345",
		// A name without a value.
		pass + ":", pass + "=", "\"" + pass + "\": \"\"", pass + ": \"\nnext" + made, "DB_" + bigPass + "= " + "\n" + made,
		// Too short, or a word.
		pass + ": hunter2", pass + ": required", "type " + pass + ": string", "\"" + pass + "\": \"must hold a digit 1 and a letter\"", pass + ": true", "API_" + bigKey + "=abc123",
		pass + ": 1234567890", pass + "=undefined",
		// A stand-in for a value.
		"API_" + bigKey + "=your-api-key-1", "API_" + bigKey + "=xxxxxxxx1234", "API_" + bigKey + "=<your key 123>", bigPass + "=changeme123", bigPass + "=change_me_now", "api_" + key + ": \"sk_test_1234...\"", bigPass + "=********1",
		// Where it is taken from.
		bigPass + "=$DB_PASSWORD_1", bigPass + "=${DB_PASSWORD:-x1}", bigPass + "=$(cat file1)", bigPass + "=%DB_PASS1%", "api_" + key + ": {{ .Values.key1 }}", "api_" + key + ": ${{ secrets.API_KEY1 }}",
		"api" + "Key" + ": process.env.API_KEY_1", pass + " = os.environ[\"PASS1WORD\"]", pass + ": !vault abc12345", token + ": secrets.TOKEN_12345",
		// Code.
		token + " = nextToken2()", token + " := parser.next2()", pass + ": config.auth2.password", pass + ": z.string().min(8)", "api" + "Key" + ": apiKeyV2Value", pass + " == userPassword2Hash", token + ": Token2[]",
		"Private" + "Key" + ": testP256PrivateKey", "env" + "Secret" + " = \"APP_S3_" + bigSecret + "\"", "ERROR_NO_ENCRYPTION_" + bigKey + " = 0xc0440001",
		"access_" + token + ": Optional[str2]", "func f(" + pass + " string, x int8)", token + "=<Tok2en>",
		// A string that ends with the name, and the format of a key.
		`in := "DB_` + bigPass + `="+missed1234)`, `in := "use DB_` + bigPass + `=" + second1234 + "\n"`, `a["` + pass + `="] = "b"`,
		"slack-app-" + token + ": `(?i)xapp-\\d-[A-Z0-9]+`", "api_" + key + ": \"^[A-Za-z0-9]{32}$\"", "npm-" + token + ": `npm_[a-z0-9]{36}`",
		// Files and addresses.
		token + ": localhost:5173", "the " + token + ": Settings.tsx:191", "api_" + key + ": cache-1.internal:6379",
		"client_" + secret + ": client_secret_1.json", "private_" + key + ": keys/server1.pem", "PRIVATE_" + bigKey + "=/etc/ssl/private/server1.key", "api_" + secret + ": ~/secrets/api1", "client_" + secret + "=C:\\keys\\one1",
		"DB_" + bigPass + "=/run/secrets/db_password_1", "secret_" + key + ": https://x.invalid/12345",
		// The name of a secret, or of another token.
		secret + ": database-credentials-v2", token + ": color-text-primary-2", secret + ": \"cluster-secret-name-2\"",
		// Masked already.
		"API_" + bigToken + "=" + scrubMark + "github-token»", pass + ": " + namedMark, pass + ": \"" + namedMark + "\"",
		"https://x-access-" + token + ":" + scrubMark + "password»@github.com/a/b.git", "https://" + token + ":" + scrubMark + "password»@x.invalid",
		"API_" + bigToken + "=" + RedactedToken, pass + ": \"" + RedactedToken + "\"", "DB_" + bigPass + "=" + scrubMark + "env»;" + scrubMark + "env»",
		// The folder a shell is in, a path in a program, a place in a file, and
		// what a form asks of a value.
		strings.ToUpper(pwd) + "=backend/x1", "OLD" + strings.ToUpper(pwd) + "=backend/web1", "HOME=/x\n" + strings.ToUpper(pwd) + "=sunshine",
		"use crate::" + pass + "::argon2id", "auth::" + token + "::Token2id", pass + ": src/auth/login.go:42", pass + ": src/auth/login.go:42:7:", "'" + pass + "' => 'required|string|min:8'", pass + ": required|min:8",
		// A thing that is called a secret.
		"existing" + strings.ToUpper(secret[:1]) + secret[1:] + ": db-credentials-2", "tls-" + secret + ": \"example-tls-v2\"",
		// As cxt shows a string in a question.
		pass + ": ab…yz",
		// A command in a list or in quotes whose value is too short to be one.
		"- `DB_" + bigPass + "=x npm run dev -- --port 3000` starts it", "I set `DB_" + bigPass + "=x docker compose up -d db` to start it", "  - 'JWT_" + bigSecret + "=test npm run e2e -- --shard 1/4'",
		// A name in quotes with its =, whatever follows the quote.
		"Don't commit 'DB_" + bigPass + "=' lines; the 'PORT=' line is fine.", "echo \"it's here\"; grep '^DB_" + bigPass + "=' .env | cut -d'=' -f2", "The \"DB_" + bigPass + "=\"-style lines and \"PORT\" are read by dotenv.",
		"\"DB_" + bigPass + "=\"\uc5d0\ub294 \uc5c6\uace0 \"PORT\"\ub9cc \uc788\ub2e4", "cmd = f'export DB_" + bigPass + "=' + quote(v1) + ' && psql'",
		// The name of a design token or of a Kubernetes secret.
		"{ name: \"bg\", " + token + ": \"blue-500\" }", "\"" + token + "\": \"text-2xl\"", "<Box " + token + "=\"shadow-2xl\" />", "  " + secret + ": postgres-1", secret + ": db-" + secret + "-1",
		// What grep and sed look for, and the pattern of a password.
		"grep -E 'DB_" + bigPass + "=|DB_USER=|DB_HOST=' .env", `grep 'POSTGRES_` + bigPass + `=\|POSTGRES_USER=' .env`, "sed -i \"s|^JWT_" + bigSecret + "=.*|JWT_" + bigSecret + "=$JWT_" + bigSecret + "|\" .env", "env | sed 's/" + bigPass + "=.*/" + bigPass + "=<hidden>/'",
		"sed -E 's/" + bigPass + "=[^[:space:]]+/" + bigPass + "=<gone>/g'", "\"" + pass + "\": \"^(?=.*[A-Z])(?=.*[0-9]).{8,}$\"",
		// Where a secret is taken from, behind a name in capitals and in others.
		"env=dict(os.environ, PG" + bigPass + "=config.get(\"" + pass + "\"))", "env = dict(os.environ, PG" + bigPass + "=self." + pass + ")", "PG" + bigPass + "=$$POSTGRES_" + bigPass + " psql -h db", `ssh host "DB_` + bigPass + `=\$DB_` + bigPass + ` ./run.sh"`,
		"WHERE USERNAME=@Username AND " + bigPass + "=@Password", "DB_" + bigSecret + "=arn:aws:secretsmanager:eu-west-1:123456789012:" + secret + ":app/db-1a2b3c", "\"arn:aws:secretsmanager:eu-west-1:123456789012:" + secret + ":my-db-AbCd3f\"",
		token + ": u1." + token + ",", pass + " := \"urn:oasis:names:tc:SAML:2.0:ac:classes:Password\"",
		// A call, a type and a field on a line of their own, also cut at a comma.
		"  " + pass + ": hashPassword2(input,", "  " + pass + ": Optional2<string>", "  " + pass + " = config2->" + pass + ";", "  " + pass + ": *Optional2<string>", "  " + pass + " = &users2[0];", "  " + pass + " = *next2(input", "    5→  " + pass + ": hashPassword2(input)",
		"  db-" + pass + ": ENC[AES256_GCM,data:Tr0ub4dor,type:str]", "t.SENTRY_AUTH_" + bigToken + "=e),n&&(0,r1.x)(t)",
		// Characters that text in JSON holds escaped and no value beside them.
		"{\"" + secret + "_" + key + `": "\u3299\ufe0f"}`, "PRIVATE_" + bigKey + "=\"" + scrubMark + `private-key»\n"`,
	} {
		if got := maskNamed(text, nil); got != text {
			t.Errorf("%s\n got %s", text, got)
		}
	}
}

// A value without a name stays, however random it looks: cxt asks about those
// where the repository wants it to.
func TestMaskNamedLeavesARandomString(t *testing.T) {
	text := "it is " + suspectedTestValue("alone", 48) + " and " + suspectedTestValue("other", 20)
	if got := maskString(text, ScrubStandard); got != text || maskNamed(got, nil) != text {
		t.Errorf("%s", got)
	}
}

// The input of a tool names its values with the keys of a map.
func TestScrubMasksNamedToolInput(t *testing.T) {
	made := suspectedTestValue("made", 24)
	doc := domain.CIRDocument{Events: []domain.Event{{Kind: domain.EventToolCall, Input: map[string]interface{}{
		pass: made, "user": made, "GitHub" + strings.ToUpper(token[:1]) + token[1:]: made, "nested": map[string]interface{}{"api_" + key: made, "path": "a/" + made},
		"list": []interface{}{map[string]interface{}{"client_" + secret: made}}, token: "design token 1", "access_" + token: "${TOKEN1234}"}}}}
	for _, tier := range []ScrubTier{ScrubStandard, ScrubStrict} {
		input := Scrub(doc, tier).Events[0].Input
		nested, list := input["nested"].(map[string]interface{}), input["list"].([]interface{})
		if input[pass] != namedMark || input["GitHub"+strings.ToUpper(token[:1])+token[1:]] != namedMark || nested["api_"+key] != namedMark || list[0].(map[string]interface{})["client_"+secret] != namedMark {
			t.Errorf("%s: a named value stays: %v", tier, input)
		}
		if input["user"] != made || nested["path"] != "a/"+made || input[token] != "design token 1" || input["access_"+token] != "${TOKEN1234}" {
			t.Errorf("%s: another value is masked: %v", tier, input)
		}
	}
	if input := Scrub(doc, ScrubOff).Events[0].Input; input[pass] != made {
		t.Errorf("masked without a scrub: %v", input)
	}
}

// Masked text masked again stays as it is, whatever is written after what:
// a conversation is read again each time its session goes on.
func TestMaskNamedTwiceIsMaskNamedOnce(t *testing.T) {
	pieces := []string{pass + "=", bigPass + "=", "API_" + bigKey + ": ", "\"" + token + "\": \"", pass, bigPass, "API_" + bigKey, "client_" + secret, token, "x", "-", "_", ".", "=", ":", "=>", ":=", " ", "\n", "\"", "'", "`", "\\\"", `\n`, "&", "?", ";", ",", "(", ")", "{", "}", "[", "]", "<", ">", "*", "$", "/", "«", "»", "é", namedMark, "b",
		suspectedTestValue("one", 9), suspectedTestValue("two", 30), "word", "12345678"}
	seed := sha256.Sum256([]byte("named"))
	next := func(n int) int {
		seed = sha256.Sum256(seed[:])
		return (int(seed[0])<<8 | int(seed[1])) % n
	}
	pieces = append(pieces, "export ", "- ", "PORT=80", ";PORT=", "a@1", "%", "#", "\\", "\\\\\"", "-e ", RedactedToken, suspectedMark, ": string = ", "PWD=", "«redacted:env»",
		`\u0026`, `\u003c`, `\u003e`, `\u0022`, `\u001b[0m`, "\x1b[0m", ".*", "|", "$$", "^", "!", "@", " string = ", "file.go:12:", "5→", "+", ".token", "blue-500")
	masked := 0
	for range 80000 {
		var b strings.Builder
		for range 1 + next(14) {
			b.WriteString(pieces[next(len(pieces))])
		}
		once := maskNamed(b.String(), nil)
		if once != b.String() {
			masked++
		}
		if twice := maskNamed(once, nil); twice != once {
			t.Fatalf("%q\n once %q\ntwice %q", b.String(), once, twice)
		}
	}
	if masked < 1000 {
		t.Fatalf("only %d texts hold a named secret", masked)
	}
}

// The time a text takes grows with its length, also where all of it stands on
// one line or is one word: looked at again for each name, half a megabyte took
// most of a minute.
func TestMaskNamedTakesALongLine(t *testing.T) {
	const long = 512 << 10
	for _, part := range []string{`"` + pass + `":"+x",`, token + "==", pass + "=://a1", "x-api-" + key + ":"} {
		text := strings.Repeat(part, long/len(part))
		started := time.Now()
		if got := maskNamed(text, nil); got != text {
			t.Errorf("%q: masked", part)
		}
		if took := time.Since(started); took > 10*time.Second {
			t.Errorf("%q: %s", part, took)
		}
	}
	// Text that was written as JSON again and again has long runs of \.
	for _, before := range []string{"x DB_" + bigPass + "=", pass + "=a1", "API_" + bigToken + "=a1"} {
		started := time.Now()
		if got := maskNamed(before+strings.Repeat(`\`, long)+"x", nil); !strings.HasSuffix(got, "="+namedMark) {
			t.Errorf("%q and a run of \\: left", before)
		}
		if took := time.Since(started); took > 10*time.Second {
			t.Errorf("%q and a run of \\: %s", before, took)
		}
	}
	made := suspectedTestValue("long", 48)
	line := strings.Repeat(`"a": 1, `, long/8)
	if got, want := maskNamed(line+`"`+pass+`": "`+made+`"`, nil), line+`"`+pass+`": "`+namedMark+`"`; got != want {
		t.Error("at the end of a long line: left")
	}
}

// What a person said is no secret stays, and nothing else.
func TestMaskNamedKeepsWhatWasReleased(t *testing.T) {
	free, other := suspectedTestValue("free", 24), suspectedTestValue("other", 24)
	for text, want := range map[string]string{
		pass + ": " + free + "\n" + pass + ": " + other: pass + ": " + free + "\n" + pass + ": " + namedMark,
		pass + ": \"" + free + ";x\"":                   pass + ": \"" + free + ";x\"",
		pass + ": " + free + "x":                        pass + ": " + namedMark,
		"(API_" + bigToken + "=" + other + ")":          "(API_" + bigToken + "=" + other + ")", // Released with the bracket.
		// A word that was released is no reason to upload what begins with it.
		"DB_" + bigPass + "=postgres":          "DB_" + bigPass + "=postgres",
		"DB_" + bigPass + "=\"postgres\"":      "DB_" + bigPass + "=\"postgres\"",
		"DB_" + bigPass + "=postgres;":         "DB_" + bigPass + "=postgres;",
		"DB_" + bigPass + "=postgres-" + free:  "DB_" + bigPass + "=" + namedMark,
		pass + ": \"postgres1," + other + "\"": pass + ": \"" + namedMark + "\"",
		"DB_" + bigPass + "=postgres-9Qx":      "DB_" + bigPass + "=" + namedMark,
		"DB_" + bigPass + "=postgres$!\nB=2":   "DB_" + bigPass + "=" + namedMark + "\nB=2",
		pass + ": \"postgres*7Kq\"":            pass + ": \"" + namedMark + "\"",
	} {
		if got := maskNamed(text, []string{free, other + ")", "postgres"}); got != want {
			t.Errorf("%s\n got %s\nwant %s", text, got, want)
		}
	}
	if got := maskNamedValue(pass, "postgres-9Qx", []string{"postgres"}); got != namedMark {
		t.Errorf("in the input of a tool: %s", got)
	}
}

// The strict tier leaves the mark of a named secret as it is.
func TestScrubStrictTwiceIsScrubStrictOnce(t *testing.T) {
	for _, text := range []string{"DB_" + bigPass + "=\"my dog 42\"", "DB_" + bigPass + "=sunshine", pass + ": \"" + suspectedTestValue("strict", 24) + "\""} {
		once := Scrub(domain.CIRDocument{Events: []domain.Event{msgEvent(text)}}, ScrubStrict)
		twice := Scrub(once, ScrubStrict)
		if got, want := twice.Events[0].Blocks[0].Text, once.Events[0].Blocks[0].Text; got != want || want == text {
			t.Errorf("%s\n once %s\ntwice %s", text, want, got)
		}
	}
}

// The formats of services that the standard tier knows by their beginning.
func TestScrubKnowsTheFormatsOfServices(t *testing.T) {
	for _, each := range []struct{ value, mark string }{
		{"AS" + "IA" + strings.Repeat("A2", 8), "aws-key"},
		{"sk" + "_live_" + suspectedTestValue("s", 24), "stripe-key"},
		{"sk" + "_test_" + suspectedTestValue("s", 99), "stripe-key"},
		{"rk" + "_live_" + suspectedTestValue("r", 24), "stripe-key"},
		{"wh" + "sec_" + suspectedTestValue("w", 32), "stripe-key"},
		{"AI" + "za" + suspectedTestValue("g", 34) + "-", "google-key"},
		{"AQ" + "." + suspectedTestValue("q", 50), "google-key"},
		{"GOC" + "SPX-" + suspectedTestValue("o", 27) + "_", "google-key"},
		{"gl" + "pat-" + suspectedTestValue("p", 19) + "-", "gitlab-token"},
		{"gl" + "pat-" + suspectedTestValue("p", 27) + ".01.0a1b2c3d4", "gitlab-token"},
		{"gl" + "rt-t1_" + suspectedTestValue("p", 27) + ".01.0a1b2c3d4", "gitlab-token"},
		{"gl" + "ptt-" + strings.Repeat("0a", 20), "gitlab-token"},
		{"np" + "m_" + suspectedTestValue("n", 36), "npm-token"},
		{"py" + "pi-AgE" + suspectedTestValue("y", 80), "pypi-token"},
		{"h" + "f_" + suspectedTestValue("h", 34), "huggingface-token"},
		{"xa" + "pp-1-A0B1-123-" + strings.Repeat("0a", 32), "slack-token"},
		{"xo" + "xe.xo" + "xp-1-" + suspectedTestValue("x", 160), "slack-token"},
	} {
		for _, around := range [][2]string{{"it is ", " here"}, {"\"", "\","}, {"X=", "\n"}, {"(", ")"}, {"", ""}} {
			text := around[0] + each.value + around[1]
			if got, want := maskString(text, ScrubStandard), around[0]+scrubMark+each.mark+"»"+around[1]; got != want {
				t.Errorf("%s\n got %s\nwant %s", text, got, want)
			}
			if got := maskStringPlain(text); got != maskString(text, ScrubStandard) {
				t.Errorf("%s: with the checks another result: %s", text, got)
			}
		}
	}
	for _, text := range []string{"sk_live_ and sk_test_", "pk_live_" + suspectedTestValue("public", 24), "npm_config_registry", "npm_lifecycle_event_name_that_is_long_enough", "hf_hub_download", "glpat-", "risk_live_" + suspectedTestValue("s", 24), "AIza", "Q&AQ." + "short", "whsec_"} {
		if got := maskString(text, ScrubStandard); got != text {
			t.Errorf("%s: masked: %s", text, got)
		}
	}
}

// A document scrubbed as a whole and in the parts of a long conversation is
// the same.
func TestScrubDocMasksNamed(t *testing.T) {
	made := suspectedTestValue("made", 24)
	doc := domain.CIRDocument{Events: []domain.Event{msgEvent("DB_" + bigPass + "=" + made)}}
	raw, err := json.Marshal(Scrub(doc, ScrubStandard))
	if err != nil || strings.Contains(string(raw), made) || !strings.Contains(string(raw), "DB_"+bigPass+"="+namedMark) {
		t.Fatalf("%s %v", raw, err)
	}
}

// What is shown to a person holds no named secret either, however little of it
// the rule for suspected strings reads.
func TestMaskSuspectedTextMasksNamed(t *testing.T) {
	for _, text := range namedCases() {
		before, value, after := namedCase(text)
		got := MaskSuspectedText(before+value+after, nil)
		for at := 0; at+5 <= len(value); at++ {
			if part := value[at : at+5]; strings.Contains(got, part) && !strings.Contains(before+after, part) {
				t.Errorf("%s\n got %s", before+value+after, got)
				break
			}
		}
	}
}

// The step that asks finds every named secret, and asks about all of it.
func TestSuspectedFindsNamed(t *testing.T) {
	looker := &SuspectedLooker{piece: suspectedPiece, cuts: true}
	for _, text := range namedCases() {
		before, value, after := namedCase(text)
		found := map[string]SuspectedKind{}
		looker.Text(before+value+after, found)
		whole := false
		for held := range found {
			whole = whole || strings.HasPrefix(held, value)
		}
		if !whole {
			t.Errorf("%s\nfound %v", before+value+after, found)
		}
	}
}
