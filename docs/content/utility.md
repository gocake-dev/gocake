---
title: "Utilities"
linkTitle: "Utilities"
group: "Digging Deeper"
weight: 10
description: "The utility package: hashing, encryption and constant-time comparison, random values, the inflector, text helpers, nested data, XML and files."
---

The package `github.com/gocake-dev/gocake/utility` holds the helpers
the rest of the framework is built on. This page describes them by topic.

## Security

### The salt

The application's secret salt is set once at start-up with
`utility.SetSalt`, from the `SECURITY_SALT` environment variable in the
applications of this repository. CSRF tokens and encryption keys derive
from it, so it must be long, random and kept out of the repository;
`utility.Salt` returns `utility.ErrSaltNotSet` until it is set. For local
development, `utility.LoadOrCreateDevSalt("tmp/security-salt")` returns
`SECURITY_SALT` when set and otherwise persists a random 32-byte hex salt
to disk (`0600`) so open forms stay valid across restarts.

### Random values

`utility.RandomBytes(n)` returns `n` bytes from `crypto/rand`, and
`utility.RandomString(n)` returns `n` hexadecimal characters made from
them; both are fit for tokens and keys. `utility.InsecureRandomBytes(n)` is
faster and predictable: use it only where nothing depends on the value
being secret.

### Encrypting a value

`utility.Encrypt(plain, key, hmacSalt)` encrypts with AES-256 in CBC mode
and prefixes an HMAC-SHA256 of the result, so `utility.Decrypt` refuses
data that was changed, or that was encrypted with another key or salt,
with an error wrapping `utility.ErrDecrypt`. The key must be at least 32
bytes long (`utility.ErrInvalidKey` otherwise). A `nil` HMAC salt means the
application's salt.

The output is binary; encode it before putting it in a cookie, a URL or a
text column. This sample keeps a value sealed as base64 text:

```go
// Seal encrypts a value for storage outside the application, such as a
// cookie or a column, as base64 text. The key must be at least 32 bytes;
// the HMAC salt is the application's (nil means utility.Salt).
func Seal(value string, key []byte) (string, error) {
	sealed, err := utility.Encrypt([]byte(value), key, nil)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Open reverses Seal. A value that was changed, or sealed with another key
// or salt, gives ok == false; other errors are the application's.
func Open(sealed string, key []byte) (value string, ok bool, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil || len(raw) == 0 {
		return "", false, nil
	}
	plain, err := utility.Decrypt(raw, key, nil)
	if errors.Is(err, utility.ErrDecrypt) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(plain), true, nil
}
```

The format is CakePHP's: data a CakePHP application encrypted with the
same key and salt decrypts here, and the other way round. By default both
the encryption and the HMAC key come from one SHA-256 of the key and the
salt, as in CakePHP. `utility.SetEncryptWithRawKey(true)` derives two
separate keys with HKDF instead (CakePHP's `Security.encryptWithRawKey`);
data encrypted in one mode does not decrypt in the other, so choose before
anything is stored.

The cipher itself is an `utility.Engine`; `utility.AES256CBC` is the
default and `utility.SetEngine` replaces it.

### Domain-separated AEAD secret box (`SecretBox`)

For encrypting database-stored application secrets at rest (webhook signing
secrets, SMTP or integration API keys, OIDC client secrets), use
`utility.NewSecretBox(primaryKeyID, primaryKey, purpose, utility.WithFallbackKeys(oldKeys))`.
`SecretBox` derives a 32-byte per-purpose key via HKDF-SHA256 from
`(masterKey, purpose)`, encrypts with AES-256-GCM using random 12-byte nonces
and AAD binding `(version, keyID, purpose)`, and outputs a versioned envelope
`v1:<keyID>:<base64>`. Empty or weak keys (< 32 bytes or all-zero) return
`utility.ErrWeakSecretKey`; `NeedsReencrypt(ciphertext)` flags ciphertexts
encrypted under fallback keys during key rotation.

### Encrypted cookies

`utility.EncryptCookie(value, key)` encrypts a cookie value in CakePHP's
cookie format: `Q2FrZQ==.` followed by the base64 of `utility.Encrypt`
under the key and the application's salt, so a CakePHP application with
the same key and salt reads gocake's cookies and the other way round.
`utility.DecryptCookie` reverses it. A cookie a client changed, made up or
emptied decrypts to `""` with no error; the error is kept for a key
shorter than 32 bytes or a missing salt.

Usually the middleware does this for you. It decrypts the cookies it
names before the application sees the request and encrypts them in every
response, whether they were set with `Response.SetCookie` or written into
a `Set-Cookie` header:

```go
// EncryptedCookies keeps the "remember" and "cart" cookies encrypted: the
// application sets and reads them in clear text, while the browser holds
// only what it can neither read nor change. Each value is bound to its
// cookie's name, so a cart copied into "remember" reads as "". Add it to
// the middleware queue before anything that reads those cookies.
func EncryptedCookies(key []byte) (*cakehttp.EncryptedCookieMiddleware, error) {
	return cakehttp.NewEncryptedCookieMiddleware([]string{"remember", "cart"}, key, cakehttp.WithBindNames())
}
```

`WithBindNames` ties each value to its cookie's name. Without it, as in
CakePHP, a client may copy the encrypted value of one named cookie into
another, and the application reads the first one's value under the second
name. Leave it off only while a CakePHP application must read the same
cookies (it would see the name and a NUL byte before the value); turning
it on makes cookies encrypted before read as `""`.

Cookie values are strings. To keep a map or a list in one cookie, write it
with `utility.ImplodeCookieValue` (JSON) and read it back with
`utility.ExplodeCookieValue`, which also understands the `key|value,...`
format of old CakePHP cookies.

### CSRF cookies

`cakehttp.NewCsrfProtectionMiddleware` checks that every request that
changes something (POST, PUT, PATCH, DELETE, or one with a body) sends back
the token of the visitor's CSRF cookie, in the `_csrfToken` field or the
`X-CSRF-Token` header. The token is signed with the salt but, as in
CakePHP, not bound to the session: whoever can set a cookie for your host,
from a subdomain or through a plain-HTTP response, can give a visitor a
token they know and then forge that visitor's requests. `HostPrefix`
names the cookie `__Host-csrfToken` and sends it Secure, at path `/`,
without a domain; browsers keep such a cookie only when this host sets it
over HTTPS, so behind HTTPS it closes that gap:

```go
// CsrfProtection checks the CSRF token of every request that changes
// something. With HostPrefix the token cookie is __Host-csrfToken, which
// browsers accept only from this host over HTTPS, so a subdomain or a
// plain-HTTP response cannot plant a token the attacker knows.
func CsrfProtection() *cakehttp.CsrfProtectionMiddleware {
	return cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HTTPOnly: true, HostPrefix: true})
}
```

### Comparing secrets

Compare a token, a signature or an HMAC with what a client sent using
`utility.ConstantEquals`, which takes the same time however many leading
bytes match:

```go
// TokenMatches compares the token a client sent with the one expected, in
// a time that does not tell an attacker how many leading bytes were right.
func TokenMatches(sent, expected string) bool {
	return utility.ConstantEquals(sent, expected)
}
```

### Hashing

`utility.Hash(data, algorithm, salt)` returns the hexadecimal digest of
the salt followed by the data. The algorithms are named as PHP's `hash()`
names them (`md5`, `sha1`, `sha256`, `sha512`, `sha3-256`, `crc32b`, and
the others `utility.HashAlgorithms()` lists), so digests match CakePHP's.
An empty algorithm means the default, `sha1`, which `utility.SetHashType`
changes; `utility.HashWithAppSalt` salts with the application's salt.

These are fast digests for checksums and keys, not password hashes: the
package `github.com/gocake-dev/gocake/authentication` hashes passwords
with bcrypt.

## Text

### Filling a template

`utility.Insert(template, data, options...)` replaces the placeholders of
a template (`:name` by default) by the values of a map. A name is never
mistaken for the start of a longer one (`:web` and `:web_site` both work),
an inserted value is not searched for placeholders again, and an escaped
placeholder (`\:name`) is kept with its escape removed. `InsertBefore`,
`InsertAfter` and `InsertEscape` change the markers (`InsertBefore("${")`
with `InsertAfter("}")` reads `${name}`), and `InsertFormat` replaces them
by a regular expression in which `%s` is the name.

`InsertClean` removes the placeholders no value filled: `utility.CleanText`
drops them with the space, "and" or "or" joining them to the text, and
`utility.CleanHTML` first drops HTML attributes that hold nothing else.
`utility.CleanInsert` does only the cleaning. The error reports an
invalid regular expression in the options.

```go
// Greeting fills a message template; a placeholder with no value is
// removed with the "and" that joined it to the rest.
func Greeting(name, team string) (string, error) {
	data := map[string]any{"name": name}
	if team != "" {
		data["team"] = team
	}
	return utility.Insert("Welcome :name and :team!", data,
		utility.InsertClean(utility.Clean{Method: utility.CleanText}))
}
```

### Splitting a list

`utility.Tokenize(data, separator, left, right)` splits at a separator
except between the bounds, and trims each piece. Different bounds nest,
like parentheses; the same bound twice opens and closes, like quotes:

```go
// Tags splits a tag list at spaces, keeping quoted tags whole.
func Tags(input string) []string {
	return utility.Tokenize(input, " ", `"`, `"`)
}
```

`utility.ToList(items, and, separator)` does the reverse for people:
`["Ana", "Ben", "Cy"]` becomes "Ana, Ben and Cy". Empty arguments mean
"and" and ", ".

```go
// Owners names the owners of a record in a sentence.
func Owners(names []string) string {
	return utility.ToList(names, "", "")
}
```

### Masking secrets

`utility.Mask(s, offset, length, "*")` hides part of a string; offsets
and lengths count characters, a negative offset counts from the end, and
`utility.MaskToEnd` masks to the end. `utility.MaskValue` hides every
occurrence of the given strings, `utility.MaskRegex` every match of the
given patterns, and `utility.MaskPartialRegex` leaves the first and last
characters of each match visible:

```go
var cardNumber = regexp.MustCompile(`\b\d{12,19}\b`)

// HideCards masks every card number in a text but its last four digits.
func HideCards(s string) (string, error) {
	return utility.MaskPartialRegex(s, []*regexp.Regexp{cardNumber}, 0, 4, "*")
}
```

Each replaced character becomes one mask character, so the text keeps its
length in characters. A mask that is not exactly one character gives
`utility.ErrMaskCharacter`.

### Shortening text

`utility.Truncate(text, length, options...)` cuts a text to at most
`length` characters, the ellipsis included, and ends it with
`utility.Ellipsis` ("…"); a text that fits comes back unchanged.
`utility.TruncateEllipsis` sets another ending ("" for none) and
`utility.TruncateExact(false)` cuts between words instead of inside one.
`utility.TruncateHTML(true)` treats the text as HTML: tags do not count,
an entity such as `&amp;` counts as one character and is never cut in
half, and the elements the cut leaves open are closed after the ellipsis:

```go
// Teaser shortens an HTML post body for a listing page: at most 120
// characters of text, cut between words, with the elements it leaves open
// closed again.
func Teaser(body string) string {
	return utility.Truncate(body, 120,
		utility.TruncateHTML(true), utility.TruncateExact(false))
}
```

The text of `style` and `script` elements is not counted. Truncate does
not make HTML safe: escape text from users before or instead of truncating
it as HTML.

`utility.TruncateByWidth` measures display width instead of characters,
for terminals and fixed-width columns: East Asian wide and fullwidth
characters count two (`utility.StringWidth` gives a string's width).
`utility.TruncateTrimWidth(true)` does the same as an option.

```go
// ColumnTitle fits a title into a fixed-width column, where Japanese or
// Chinese characters take two columns each.
func ColumnTitle(title string) string {
	return utility.TruncateByWidth(title, 20, utility.TruncateEllipsis("..."))
}
```

`utility.Tail` cuts from the start instead and puts the ellipsis in
front; it takes `TruncateEllipsis` and `TruncateExact`:

```go
// ShortPath keeps the end of a long file path, which is the part that
// tells files apart.
func ShortPath(path string) string {
	return utility.Tail(path, 30)
}
```

### Search results

`utility.Excerpt(text, phrase, radius, ellipsis)` returns the text around
the first occurrence of a phrase, found whatever its case, with `radius`
characters on each side and the ellipsis where the text was cut.
`utility.Highlight(text, phrases, options...)` puts markup around every
occurrence of each phrase, ignoring case. `HighlightFormat` sets the
markup, in which `\1` is the phrase as it appears in the text (one format
for all phrases, or one per phrase); `HighlightHTML(true)` leaves tags and
attributes alone; `HighlightLimit(n)` marks only the first `n`
occurrences of each phrase; `HighlightRegex` changes the search pattern,
`%s` standing for the phrase (``(?i)\b%s\b`` matches whole words).

```go
// SearchResult shows the text around the first match of a search term,
// with every occurrence of the term marked.
func SearchResult(text, term string) (string, error) {
	excerpt := html.EscapeString(utility.Excerpt(text, term, 80, utility.Ellipsis))
	return utility.Highlight(excerpt, []string{html.EscapeString(term)},
		utility.HighlightFormat(`<mark>\1</mark>`), utility.HighlightHTML(true))
}
```

The sample excerpts the plain text first and escapes the result, so the
cut never falls inside an entity, and highlights the escaped term in the
escaped text. The error reports a pattern that does not compile, or a
number of formats that matches neither one nor the number of phrases
(`utility.ErrHighlightFormat`).

### Slugs and wrapped text

`utility.Slug(text, options...)` makes a URL-safe slug: letters are
transliterated to ASCII (accented Latin letters lose their accents,
Cyrillic is spelled in Latin letters), and every run of other characters
becomes one "-". `SlugReplacement` sets the separator, `SlugPreserve`
keeps the given characters, and `SlugTransliterator` replaces the
transliteration for one call (`nil` keeps the text's own letters).
`utility.SetTransliterator(t)` sets the transliterator every slug uses
by default, for a language with its own spelling rules (German Äpfel as
Aepfel, say); a `Transliterator` is a plain `func(string) string`, and
`nil` restores the built-in one, `utility.AnyLatinASCII`.
`utility.Transliterate` applies the current default. The case is kept:

```go
// URLSlug turns a title into the lower-case slug of an article's address.
func URLSlug(title string) string {
	return strings.ToLower(utility.Slug(title))
}
```

`utility.WordWrap(text, width, break, cut)` wraps each line at spaces,
counting characters, not bytes. `utility.Wrap(text, options)` wraps and
indents the lines from `IndentAt` on with `Indent`; `utility.WrapBlock`
wraps the indented lines again so that indent and text together stay
within `Width`, which suits help text:

```go
// HelpParagraph wraps a paragraph of command help to 40 columns, indented
// under its option name.
func HelpParagraph(text string) string {
	return utility.WrapBlock(text, utility.WrapOptions{Width: 40, Indent: "    "})
}
```

### Sizes, identifiers and code points

`utility.ParseFileSize` reads sizes as people write them: "512", "512B",
"1.5KB", "2m", "1G" (units are powers of 1024, in either case). Anything
else gives `utility.ErrFileSize`, so the caller chooses the fallback:

```go
// UploadLimit reads a size such as "2MB" from configuration, with a
// fallback for a value with no known unit.
func UploadLimit(setting string) int64 {
	n, err := utility.ParseFileSize(setting)
	if err != nil {
		return 2 << 20
	}
	return n
}
```

`utility.UUID()` returns a random version 4 UUID from `crypto/rand`;
`utility.SetUUIDGenerator` installs another generator, and `nil` restores
the default. `utility.IsMultibyte` reports whether a string has bytes
outside ASCII, and `utility.UTF8` and `utility.ASCII` convert between text
and code points (up to U+FFFF, as CakePHP does).

## Hash: paths into nested data

The package `github.com/gocake-dev/gocake/utility/cakehash` reads nested
data (decoded JSON, configuration maps, query results) with
dot-separated paths. It works on slices and arrays of any element type,
maps with string or integer keys, and values that implement
`cakehash.Container`. A Go map has no order, so its integer keys are visited
in numeric order and then its other keys in byte order; keep data whose
order matters in a slice.

`cakehash.Get(data, path, default)` follows plain keys, and returns the default
when a key is missing or holds `nil`. `cakehash.GetParts` takes the keys
already split, for keys that contain a dot:

```go
// MailHost reads a nested setting, with a default when it is missing.
func MailHost(config map[string]any) string {
	host, _ := cakehash.Get(config, "Email.default.host", "localhost").(string)
	return host
}
```

`cakehash.Extract(data, path)` also understands patterns: `{n}` matches the
numeric keys, `{s}` the others and `{*}` every key, and a part may carry
conditions on the matched value's own keys: `[id]` (present and not nil),
`[id=2]`, `[id!=2]`, `[n>2]`, `[n<=2]` and `[name=/^ab/i]` for a regular
expression. Numbers written as strings compare as numbers, and a boolean
matches both `1` and `true`. The result is a `[]any` of the matches in
order:

```go
// ActiveNames returns the name of every active member of a
// team, as decoded from a JSON document.
func ActiveNames(team map[string]any) []any {
	names, _ := cakehash.Extract(team, "members.{n}[active=true].name").([]any)
	return names
}
```

A path without patterns returns what `Get` finds: a single value in a
one-element `[]any`, or the container itself. `cakehash.Check(data, path)`
reports whether a path matches anything.

### Writing with paths

`cakehash.Insert(data, path, value)` and `cakehash.Remove(data, path)`
take the same paths. A plain path creates the levels it walks through;
a pattern path writes at, or removes, every match, and a container that
a removal leaves empty is removed too. Neither changes the slices and
maps it is given: it returns a copy of the containers along the path
and shares the rest. A value implementing `cakehash.MutableContainer`
(a `Container` with `Set` and `Delete`) is changed in place instead.

```go
// MarkAllRead sets read on every message of an inbox and drops their
// drafts. The inbox passed in is left as it was.
func MarkAllRead(inbox map[string]any) (any, error) {
	marked, err := cakehash.Insert(inbox, "messages.{n}.read", true)
	if err != nil {
		return nil, err
	}
	return cakehash.Remove(marked, "messages.{n}.draft")
}
```

A container rewritten this way comes back as a `[]any` or a
`map[string]any`. Removing an element from the middle of a list
leaves a map keyed by the remaining indexes, so positions are not
renumbered. Data that is not a container, and a read-only `Container`
that would have to change, give an error wrapping
`cakehash.ErrNotArray`.

### Keys and values from paths

`cakehash.Combine(data, keys, values, groupPath)` builds a
`map[string]any`. Its keys come from one selector and its values from
another; `groupPath`, when not empty, groups the pairs by another value.
A selector is `cakehash.Path(path)`, or `cakehash.Formatted(format,
paths...)` to build strings from several paths. The zero `Selector` as
keys numbers the entries from "0"; as values it makes every value
`nil`. Keys that do not pair up with values are an error
(`cakehash.ErrCombineCount`).

```go
// CityOptions maps each city's id to its "name (country)" label,
// grouped by region, as a grouped select box wants them.
func CityOptions(cities []any) (map[string]any, error) {
	return cakehash.Combine(cities,
		cakehash.Path("{n}.id"),
		cakehash.Formatted("%s (%s)", "{n}.name", "{n}.country"),
		"{n}.region")
}
```

`cakehash.Format(data, paths, format)` is the formatting on its own: one
string for each value of the first path. Formats follow PHP's `sprintf`,
including positional arguments such as `%2$s`.

### Reshaping nested data

`cakehash.Merge(data, more...)` merges each further value into `data`
in turn. Where both hold a non-empty array under a key, the two are
merged in the same way; where `data` already holds an integer key, the
new value is appended under the next free integer key, so lists grow
instead of being overwritten; any other key is replaced. A scalar
argument counts as a one-element list. The values passed in are not
changed:

```go
// Settings layers an application's settings over the defaults: nested
// maps merge key by key, a value set by the application wins.
func Settings(defaults, app map[string]any) any {
	return cakehash.Merge(defaults, app)
}
```

`cakehash.Flatten(data, separator)` collapses nested data into one map
keyed by paths, and `cakehash.Expand(fields, separator)` builds the
nested data back. Empty arrays and `Container` values are leaves.
`Expand` returns an error wrapping `cakehash.ErrNotArray` when a scalar
stands where a longer path needs an array:

```go
// FormFields turns nested data into the dotted field names an HTML form
// posts, and Nested turns such fields back into nested data.
func FormFields(record map[string]any) map[string]any {
	return cakehash.Flatten(record, ".")
}

// Nested is the inverse of FormFields.
func Nested(fields map[string]any) (any, error) {
	return cakehash.Expand(fields, ".")
}
```

`cakehash.Nest(rows, options)` builds a tree from flat rows that each
name their parent, such as threaded comments or nested categories. Each
row gets the list of rows that name it under `Children` (default
`children`); the rows with no parent, or a parent that is not among the
rows, are returned in order. Without paths, `Nest` looks for `id` and
`parent_id` under the first key of the first row, the shape of a model
result set (`{n}.Category.id`). Parent ids are compared loosely, so a
`"1"` from a database driver finds the row with id `1`. `Root` keeps
only the rows whose id or parent id is exactly that value; without it,
only the top-level rows sharing the first one's parent id are kept.
`Nest` returns an error wrapping `cakehash.ErrNest` when no row is a
top-level row or a repeated id would make a row its own ancestor:

```go
// Thread turns comment rows, each naming the comment it replies to,
// into a tree of replies.
func Thread(rows []any) ([]any, error) {
	return cakehash.Nest(rows, cakehash.NestOptions{
		IDPath:     "{n}.id",
		ParentPath: "{n}.reply_to",
		Children:   "replies",
	})
}
```

The other functions in this group:

- `MergeDiff(data, compare)` adds the keys of `compare` that `data`
  lacks, at every depth, and never replaces a value of `data`.
- `Diff(data, compare)` keeps the elements the two do not share.
  Values are compared loosely, the way PHP's `==` compares them (`true`
  equals `1`, `"1e3"` equals `"1000"`).
- `Contains(data, needle)` reports whether `data` holds every key and
  value of `needle`, comparing values in the same loose way.
- `Filter(data, keep)` removes values at every depth. With a nil `keep`
  it removes `nil`, `false`, `""` and empty arrays but keeps `0` and
  `"0"`. Keys are kept, so a filtered list with gaps comes back as a
  map.
- `Normalize(data, assoc, def)` turns `["Timestamp", "Tree": {...}]`
  style lists into a map from each name to its options, with `def` for
  the bare names.
- `Numeric`, `Dimensions` and `MaxDimensions` describe data:
  `Dimensions` follows first elements only, `MaxDimensions` every
  branch.
- `Map`, `Reduce` and `Apply` run a function over the values a path
  selects: on each value, as a fold starting from `nil`, or on all of
  them at once.

### Sorting by a path

`cakehash.Sort(data, path, direction, type)` orders the elements of
`data` by the value `path` selects in each of them. The direction is
`cakehash.Asc` or `cakehash.Desc`; `cakehash.SortType` chooses how
values compare:

- `SortRegular` (the zero value) compares the way PHP's `<=>` does:
  numeric strings as numbers, other strings byte by byte, arrays after
  everything else.
- `SortNumeric` compares numbers, reading the leading number of a
  string, so `"66,000"` counts as 66.
- `SortString` compares byte by byte, so capitals come first.
- `SortNatural` compares strings with their digit runs as numbers.
- `SortLocale` collates with the rules of the BCP 47 tag in `Locale`
  (the root collation when it is empty), so `"Äpfel"` sorts next to
  `"Apfel"`.

`IgnoreCase` lower-cases the values first. An element where `path`
finds no value sorts as `nil`, which comes first in ascending order.
Elements with equal values keep their order. Data with numeric keys
comes back as a `[]any` list. Data with other keys comes back as a
`*cakehash.Ordered`, a read-only `Container` that keeps the keys in
their sorted order: `Keys` lists them and `All` yields the elements:

```go
// MenuByWeight orders menu entries, keyed by name, by their weight. The
// result keeps the names, in the new order.
func MenuByWeight(menus map[string]any) *cakehash.Ordered {
	sorted, _ := cakehash.Sort(menus, "{s}.weight", cakehash.Asc, cakehash.SortType{Kind: cakehash.SortNumeric}).(*cakehash.Ordered)
	return sorted
}

// ByFilename lists uploads in the order a person expects, "img2" before
// "img10", ignoring case.
func ByFilename(uploads []any) []any {
	sorted, _ := cakehash.Sort(uploads, "{n}.file", cakehash.Asc, cakehash.SortType{Kind: cakehash.SortNatural, IgnoreCase: true}).([]any)
	return sorted
}
```

## XML

The package `github.com/gocake-dev/gocake/utility/cakexml` reads and
writes XML documents through one small tree: a `*cakexml.Document` whose
`Children` hold the root `*cakexml.Element` with the comments, processing
instructions and DOCTYPE around it. An element has its qualified `Name`
(`"soap:Body"`), its `Attrs` in order and its `Children`; `Text` returns
the text directly inside it, `Child` finds a child element by name and
`Elements` lists them. `Document.XML` writes the document with its XML
declaration, `Element.XML` one element alone.

### Building documents from data

`cakexml.FromArray(data, opts)` builds a document from nested maps and
slices with exactly one top-level key, the root element. A key names an
element; a key starting with `@` is an attribute, `@` alone the element's
text, `xmlns:prefix` a namespace declaration and `xmlns:` the element's
default namespace. A slice repeats its element. Scalars are written as
their string form, `true` as `1`, `false` as `0` and `nil` as an empty
element. `ArrayOptions` selects the `cakexml.Attributes` format, which
writes every scalar as an attribute instead of a child element, `Pretty`
output indented by two spaces, and the `Version` and `Encoding` of the
declaration (`OmitEncoding` leaves the encoding out):

```go
// Feed writes an RSS document for items, indented for people to read.
func Feed(title string, items []Item) (string, error) {
	entries := make([]any, 0, len(items))
	for _, it := range items {
		entries = append(entries, map[string]any{"title": it.Title, "link": it.Link})
	}
	doc, err := cakexml.FromArray(map[string]any{
		"rss": map[string]any{
			"@version": "2.0",
			"channel":  map[string]any{"title": title, "item": entries},
		},
	}, cakexml.ArrayOptions{Pretty: true})
	if err != nil {
		return "", err
	}
	return doc.XML(), nil
}
```

A Go map has no order, so its elements are written in the order
`cakehash` visits keys. When the order of the elements matters, pass a
`cakehash.Container`, which yields its keys in its own order. Data that
cannot be a single document (no key or several at the top, a numeric
key, a list under an `@` key, a name that is not an XML name) is an error
wrapping `cakexml.ErrXML`.

### Reading documents

`cakexml.Build(input, opts)` parses a string. It refuses text without
markup, and reads a file only when `BuildOptions.ReadFile` is set and the
input names an existing file, so request data cannot make it open local
files. The DOCTYPE's entities read as nothing unless `LoadEntities` is
set, which expands internal entities; external entities are never
fetched. Nesting is limited to 256 levels and a text node to 10 MB unless
`ParseHuge` is set. A document declared in another encoding than UTF-8 is
decoded on input and written back in that encoding.

`cakexml.ToArray(element)` turns an element into nested maps: the element's
name maps to its trimmed text when it has neither attributes nor child
elements, else to a map with `@name` for each attribute, each child's
name for its content and `@` for its text. Children sharing a name become
a `[]any` in document order. Prefixed elements and attributes keep their
prefix. The result reads well with `cakehash`:

```go
// OrderStatus reads the status of an order from a supplier's XML reply,
// such as <reply><order id="7" status="shipped"/></reply>.
func OrderStatus(body string) (string, error) {
	doc, err := cakexml.Build(body, cakexml.BuildOptions{})
	if err != nil {
		return "", err
	}
	data, err := cakexml.ToArray(doc.Root())
	if err != nil {
		return "", err
	}
	status, ok := cakehash.Get(data, "reply.order.@status", nil).(string)
	if !ok {
		return "", errors.New("feeds: the reply has no order status")
	}
	return status, nil
}
```

### Reading HTML

`cakexml.LoadHTML(input, opts)` reads an HTML page into the same tree.
It builds the tree as libxml's HTML parser does, which PHP's DOM uses: it
supplies the `html`, `head`, `body` and `p` elements a page leaves out,
lets a start tag end the elements it closes (a `<p>` ends an open `p`, an
`<li>` an open `li`), ignores end tags that match nothing, and keeps the
content of `script` and `style` unescaped. Malformed markup is not an
error; a page with no element in it is, and so is nesting deeper than
256 levels unless `HTMLOptions.ParseHuge` is set. A page without a
DOCTYPE gets the HTML 4.0 Transitional one, as in PHP. `Child` returns
nil for a missing element, also when called on nil, so lookups chain:

```go
// PageTitle reads the title of an HTML page, which may leave out the
// html, head and body tags HTML lets a page omit.
func PageTitle(page string) (string, error) {
	doc, err := cakexml.LoadHTML(page, cakexml.HTMLOptions{})
	if err != nil {
		return "", err
	}
	title := doc.Root().Child("head").Child("title")
	if title == nil {
		return "", errors.New("feeds: the page has no title")
	}
	return title.Text(), nil
}
```

`Document.HTML` writes the page back as HTML (void elements such as
`<br>` without an end tag, boolean attributes such as `disabled` without
a value), and `Element.HTML` one element. Input and output are UTF-8.

## Files and paths

The package `github.com/gocake-dev/gocake/utility/cakefs` lists
directories, writes files and copies or deletes directory trees, and has
four helpers for forward-slash paths.

### Listing a directory

`cakefs.Find(ctx, dir, filter)` yields the entries of one directory in
name order, hidden ones included; `cakefs.FindRecursive(ctx, dir, filter)`
yields everything below it, each directory after its contents, and skips
names starting with a dot together with whatever is under them. Both
return an `iter.Seq2[cakefs.File, error]` for a `range` loop: a directory
that cannot be read, or a cancelled context, ends the loop with one
error. Symbolic links are listed but not entered.

A `cakefs.File` has the entry's `Path` (the directory joined with its
name), `Name`, `Ext` (the text after the last dot) and `Type`; `IsDir`
and `IsFile` follow a symbolic link to its target. The filter is a
`func(cakefs.File) bool` choosing what is yielded (directories are still
entered when the filter rejects them), `cakefs.MatchPath(re)` keeps the
entries whose path matches a regular expression, and `nil` keeps all.

### Searching with a Finder

A `cakefs.Finder` searches one or more directories with chained
conditions; its zero value searches recursively and skips hidden
entries. `In(dir)` adds a directory to search, and `Files(ctx)`,
`Directories(ctx)` or `All(ctx)` run the search, yielding
`iter.Seq2[cakefs.File, error]` like `Find`, in name order with each
directory before its contents. The conditions:

| Method | Keeps |
|---|---|
| `Name(glob)`, `NotName(glob)` | entries whose base name matches (or does not match) the glob |
| `Exclude(name)` | everything except directories of that name, which are not entered |
| `Path(substring)`, `NotPath(substring)` | files whose forward-slash path contains (or does not contain) the text |
| `PathRegexp(re)`, `NotPathRegexp(re)` | files whose forward-slash path matches (or does not match) the regular expression |
| `Pattern(glob)` | entries whose path relative to the searched directory matches the glob |
| `Depth(level, op)` | entries whose depth (0 directly in the searched directory) compares with `level` by `cakefs.DepthEqual`, `DepthLessThan` and the other operators |
| `Filter(func(file, relativePath) bool)` | entries the function keeps |
| `IgnoreHiddenFiles(false)`, `Recursive(false)` | dot entries too; only the top level |

Conditions of one kind are alternatives and different kinds must all
hold. The path conditions never stop the search at a directory, so
`NotPath("Controller")` still finds files under `src`. A symbolic link
to a directory is yielded as a directory but not entered. The search
uses the conditions as they are when `Files` is called:

```go
// Sources lists the Go files below each of dirs that are not tests,
// skipping vendor and testdata directories and anything hidden.
func Sources(ctx context.Context, dirs ...string) ([]string, error) {
	finder := new(cakefs.Finder).Name("*.go").NotName("*_test.go").
		Exclude("vendor").Exclude("testdata")
	for _, dir := range dirs {
		finder.In(dir)
	}
	var out []string
	for f, err := range finder.Files(ctx) {
		if err != nil {
			return nil, err
		}
		out = append(out, f.Path)
	}
	return out, nil
}
```

### Paths

`cakefs.Normalize(path, trailing)` turns backslashes into slashes,
collapses repeated slashes and removes the trailing one, or with
`trailing` makes sure there is one. `cakefs.MakeRelative(path, from)`
returns `path` as seen from `from` (`../other/path`), comparing the two
as text. `cakefs.Join(segments...)` joins with single slashes and, unlike
`path.Join`, keeps `.` and `..`. `cakefs.Matches(pattern, path)` matches
a glob: `*` matches within one path segment, `**` across segments and
`?` one byte other than a slash; everything else is literal. Together
they list a tree by glob:

```go
// Templates lists the files below dir whose path relative to dir matches
// glob, as forward-slash paths relative to dir.
func Templates(ctx context.Context, dir, glob string) ([]string, error) {
	var out []string
	isFile := func(f cakefs.File) bool { return f.IsFile() }
	for f, err := range cakefs.FindRecursive(ctx, dir, isFile) {
		if err != nil {
			return nil, err
		}
		rel := cakefs.MakeRelative(f.Path, dir)
		if cakefs.Matches(glob, rel) {
			out = append(out, rel)
		}
	}
	return out, nil
}
```

### Writing, copying and deleting

`cakefs.DumpFile(ctx, filename, content)` creates the missing parent
directories and writes the file, under an exclusive `flock` on Unix so
that writers taking the lock do not interleave. `cakefs.Mkdir(ctx, dir,
mode)` creates a directory and its parents with exactly `mode`, whatever
the process umask. `cakefs.CopyDir(ctx, source, destination)` copies a
tree, hidden files included, overwriting files that exist and following
symbolic links (a link back into the tree being copied is an error).
`cakefs.DeleteDir(ctx, path)` removes a tree without following the links
in it; a path that does not exist is not an error, and one that is not a
directory is `cakefs.ErrNotDirectory`. Files and directories these
functions create get the usual modes less the umask:

```go
// Publish replaces target with a copy of source and records where the
// copy came from in a file next to it.
func Publish(ctx context.Context, source, target string) error {
	if err := cakefs.DeleteDir(ctx, target); err != nil {
		return err
	}
	if err := cakefs.CopyDir(ctx, source, target); err != nil {
		return err
	}
	return cakefs.DumpFile(ctx, filepath.Join(target, ".published"), source+"\n")
}
```
