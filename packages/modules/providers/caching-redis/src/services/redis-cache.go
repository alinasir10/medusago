// Package services mirrors @medusajs/caching-redis/src/services.
package services

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	mathrand "math/rand/v2"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/redis/go-redis/v9"

	"github.com/hitkey-io/medusago/packages/core/utils/src/caching"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	"github.com/hitkey-io/medusago/packages/modules/caching/src/types"
)

// Identifier mirrors RedisCachingProvider.identifier.
const Identifier = "cache-redis"

const (
	// entryFormat is written to every entry's fmt field. Entries without it
	// were written by an earlier version of this provider, are not tracked by
	// tag versions, and are cache misses.
	entryFormat = "2"
	// A tag version key lives at least tagVersionMinTTL seconds plus a random
	// jitter, so tags created together don't expire at the same second.
	tagVersionMinTTL    = 7 * 24 * 60 * 60
	tagVersionTTLJitter = 24 * 60 * 60
	// versionExpiryMargin: an entry stops skipping the tag check this many
	// seconds before its earliest tag version key expires.
	versionExpiryMargin = 60
	entryScanBatchSize  = 500
	// generationBuckets is the number of fixed generation buckets in
	// <prefix>gens.
	generationBuckets = 64
	// unvalidatedGeneration never matches a generation token: the next read
	// revalidates the entry once.
	unvalidatedGeneration = "_"
)

// recordEntryGenerationScript mirrors RECORD_ENTRY_GENERATION_SCRIPT: KEYS[1]
// is an entry, ARGV[1] a serialized generation map, ARGV[2] the write nonce
// observed when the entry was read. The generation is recorded only if the
// entry still holds that write. The text is byte-identical to upstream so
// both runtimes share the script SHA.
var recordEntryGenerationScript = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'w') == ARGV[2] then
  redis.call('HSET', KEYS[1], 'gen', ARGV[1])
end
`)

// rotateTagVersionsScript mirrors ROTATE_TAG_VERSIONS_SCRIPT: KEYS[1] is the
// generations hash, KEYS[2..n] tag version keys, ARGV[1] the new generation
// token, ARGV[2] the new version token, ARGV[3] its TTL in seconds and
// ARGV[4..] the bucket of each version key. Existing version keys are rotated
// and the buckets of the rotated ones updated, atomically.
var rotateTagVersionsScript = redis.NewScript(`
local rotated = 0
local bumped = {}
for i = 2, #KEYS do
  if redis.call('SET', KEYS[i], ARGV[2], 'EX', ARGV[3], 'XX') then
    rotated = 1
    local bucket = ARGV[i + 2]
    if not bumped[bucket] then
      bumped[bucket] = true
      redis.call('HSET', KEYS[1], bucket, ARGV[1])
    end
  end
end
return rotated
`)

// RedisCachingProvider mirrors RedisCachingProvider: per-tag version tokens
// and 64 generation buckets.
//
// An entry is a hash <prefix><key> { data, fmt, gen, until, w, tags,
// versions, auto } (data: a format byte, 0 plain or 1 gzip, then the JSON).
// Each tag has a version key (tv:<hash> for auto-invalidating entries,
// tvm:<hash> for autoInvalidate: false); an entry records the versions it saw
// on write and clear({ tags }) rotates those keys without touching entries.
// <prefix>gens holds the generation tokens of the tag scopes, so a read skips
// the tag versions while its buckets haven't changed.
type RedisCachingProvider struct {
	client               redis.UniversalClient
	keyNamePrefix        string
	defaultTTL           int
	compressionThreshold int
	hasher               func(string) string
	logger               *slog.Logger
}

// Options are the provider options (ttl, compressionThreshold).
type Options struct {
	TTL                  *int
	CompressionThreshold *int
}

// NewRedisCachingProvider mirrors the constructor (ttl 3600, compression
// threshold 2048). Upstream registers its two Lua scripts with defineCommand
// (EVALSHA); redis.Script does the same (EVALSHA, EVAL on NOSCRIPT).
func NewRedisCachingProvider(client redis.UniversalClient, prefix string, hasher func(string) string, logger *slog.Logger, opts Options) *RedisCachingProvider {
	if logger == nil {
		logger = slog.Default()
	}
	p := &RedisCachingProvider{client: client, keyNamePrefix: prefix, defaultTTL: 3600, compressionThreshold: 2048, hasher: hasher, logger: logger}
	if opts.TTL != nil {
		p.defaultTTL = *opts.TTL
	}
	if opts.CompressionThreshold != nil {
		p.compressionThreshold = *opts.CompressionThreshold
	}
	return p
}

// Client returns the Redis client.
func (p *RedisCachingProvider) Client() redis.UniversalClient { return p.client }

// Shutdown closes the connection.
func (p *RedisCachingProvider) Shutdown(context.Context) error { return p.client.Close() }

// isConnectionError mirrors isConnectionError.
func isConnectionError(err error) bool {
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	msg := err.Error()
	for _, s := range []string{"ECONNREFUSED", "ENOTFOUND", "ETIMEDOUT", "ECONNRESET", "EPIPE", "connection refused", "client is closed",
		"Connection is closed", "i/o timeout", "broken pipe", "connection reset"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func (p *RedisCachingProvider) keyName(key string) string { return p.keyNamePrefix + key }

func (p *RedisCachingProvider) generationsKey() string { return p.keyNamePrefix + "gens" }

func (p *RedisCachingProvider) versionKey(hashedTag string, autoInvalidate bool) string {
	if autoInvalidate {
		return p.keyNamePrefix + "tv:" + hashedTag
	}
	return p.keyNamePrefix + "tvm:" + hashedTag
}

func (p *RedisCachingProvider) isInternalKey(keyName string) bool {
	return keyName == p.generationsKey() || strings.HasPrefix(keyName, p.keyNamePrefix+"tv:") || strings.HasPrefix(keyName, p.keyNamePrefix+"tvm:")
}

// generationBucket mirrors #getGenerationBucket: the bucket of the scope of a
// tag (what precedes ":", such as Product).
func (p *RedisCachingProvider) generationBucket(tag string) string {
	scope, _, _ := strings.Cut(tag, ":")
	var acc uint32
	for _, c := range []byte(p.hasher(scope)) {
		acc = acc*31 + uint32(c)
	}
	return strconv.Itoa(int(acc % generationBuckets))
}

func newToken() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func versionTTL(entryTTL int) int {
	if entryTTL == 0 {
		return 0
	}
	return max(entryTTL+60, tagVersionMinTTL) + mathrand.IntN(tagVersionTTLJitter)
}

// newVersionToken is "<expiry in epoch seconds, 0: none>~<random>".
func newVersionToken(ttl int) string {
	var expiresAt int64
	if ttl != 0 {
		expiresAt = time.Now().Unix() + int64(ttl)
	}
	return strconv.FormatInt(expiresAt, 10) + "~" + newToken()
}

// freshUntil mirrors #getFreshUntil.
func freshUntil(versions []string) string {
	earliest := int64(math.MaxInt64)
	for _, v := range versions {
		head, _, _ := strings.Cut(v, "~")
		expiresAt, err := strconv.ParseInt(head, 10, 64)
		if err != nil {
			return "0"
		}
		if expiresAt > 0 {
			earliest = min(earliest, expiresAt)
		}
	}
	if earliest == math.MaxInt64 {
		return "inf"
	}
	return strconv.FormatInt(earliest-versionExpiryMargin, 10)
}

func isBefore(until string) bool {
	if until == "inf" {
		return true
	}
	n, err := strconv.ParseFloat(until, 64)
	return err == nil && float64(time.Now().UnixMilli())/1000 < n
}

// parseGenerationMap returns nil unless the value is a non empty map.
func parseGenerationMap(value string) map[string]string {
	var m map[string]string
	if value == "" || json.Unmarshal([]byte(value), &m) != nil || len(m) == 0 {
		return nil
	}
	return m
}

// stringifyGenerationMap mirrors JSON.stringify of the generation map: integer
// keys come in ascending order.
func stringifyGenerationMap(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, _ := strconv.Atoi(keys[i])
		b, _ := strconv.Atoi(keys[j])
		return a < b
	})
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Quote(k) + ":" + strconv.Quote(m[k]))
	}
	b.WriteByte('}')
	return b.String()
}

type entryMetadata struct {
	format         string
	tags, versions []string
	autoInvalidate bool
}

func parseMetadata(format, tags, versions, auto string) entryMetadata {
	m := entryMetadata{format: format, autoInvalidate: auto != "0"}
	_ = json.Unmarshal([]byte(tags), &m.tags)
	_ = json.Unmarshal([]byte(versions), &m.versions)
	return m
}

// field reads a reply of HMGET ("" and false for a missing field).
func field(values []any, i int) (string, bool) {
	if i >= len(values) {
		return "", false
	}
	s, ok := values[i].(string)
	return s, ok
}

func ignoreNil(err error) error {
	if errors.Is(err, redis.Nil) {
		return nil
	}
	return err
}

// areCurrent mirrors #areCurrent: whether the versions an entry recorded are
// still those of its tags.
func (p *RedisCachingProvider) areCurrent(ctx context.Context, entries []entryMetadata) ([]bool, error) {
	var keys []string
	index := map[string]int{}
	for _, e := range entries {
		for _, tag := range e.tags {
			k := p.versionKey(tag, e.autoInvalidate)
			if _, ok := index[k]; !ok {
				index[k] = len(keys)
				keys = append(keys, k)
			}
		}
	}
	var current []any
	if len(keys) > 0 {
		var err error
		if current, err = p.client.MGet(ctx, keys...).Result(); err != nil {
			return nil, err
		}
	}
	out := make([]bool, len(entries))
	for i, e := range entries {
		if e.format != entryFormat || len(e.tags) != len(e.versions) {
			continue
		}
		out[i] = true
		for j, tag := range e.tags {
			if v, ok := field(current, index[p.versionKey(tag, e.autoInvalidate)]); !ok || v != e.versions[j] {
				out[i] = false
				break
			}
		}
	}
	return out, nil
}

// discardEntries removes outdated entries, ignoring errors. Upstream doesn't
// wait for it: its single connection runs the UNLINK before any later write.
// With a connection pool it must be awaited, or it could remove an entry
// written meanwhile.
func (p *RedisCachingProvider) discardEntries(ctx context.Context, keyNames []string) {
	if len(keyNames) > 0 {
		_ = p.client.Unlink(ctx, keyNames...).Err()
	}
}

// resolveVersions mirrors #resolveVersions: the generation map and the tag
// versions an entry records on write, creating the missing ones. false: a
// reply is missing and the entry can't be written.
func (p *RedisCachingProvider) resolveVersions(ctx context.Context, buckets, hashedTags []string, autoInvalidate bool, entryTTL int) (string, []string, bool, error) {
	versionKeys := make([]string, len(hashedTags))
	for i, t := range hashedTags {
		versionKeys[i] = p.versionKey(t, autoInvalidate)
	}
	read := p.client.Pipeline()
	genCmd := read.HMGet(ctx, p.generationsKey(), buckets...)
	versionCmd := read.MGet(ctx, versionKeys...)
	if _, err := read.Exec(ctx); ignoreNil(err) != nil {
		return "", nil, false, err
	}
	gens, versions := genCmd.Val(), versionCmd.Val()
	if len(gens) != len(buckets) || len(versions) != len(versionKeys) {
		return "", nil, false, nil
	}
	missing := func(values []any) []int {
		var out []int
		for i, v := range values {
			if v == nil {
				out = append(out, i)
			}
		}
		return out
	}
	missingBuckets, missingVersions := missing(gens), missing(versions)
	anyVersionExisted := len(missingVersions) < len(versionKeys)
	if len(missingBuckets) > 0 || len(missingVersions) > 0 {
		create := p.client.Pipeline()
		for _, i := range missingBuckets {
			create.HSetNX(ctx, p.generationsKey(), buckets[i], newToken())
		}
		for _, i := range missingVersions {
			ttl := versionTTL(entryTTL)
			create.SetNX(ctx, versionKeys[i], newVersionToken(ttl), secs(ttl))
		}
		// Read back in the same round trip: a concurrent writer may have won NX
		var createdGens, createdVersions *redis.SliceCmd
		if len(missingBuckets) > 0 {
			names := make([]string, len(missingBuckets))
			for i, b := range missingBuckets {
				names[i] = buckets[b]
			}
			createdGens = create.HMGet(ctx, p.generationsKey(), names...)
		}
		if len(missingVersions) > 0 {
			names := make([]string, len(missingVersions))
			for i, v := range missingVersions {
				names[i] = versionKeys[v]
			}
			createdVersions = create.MGet(ctx, names...)
		}
		if _, err := create.Exec(ctx); ignoreNil(err) != nil {
			return "", nil, false, err
		}
		if createdGens != nil {
			for i, v := range createdGens.Val() {
				gens[missingBuckets[i]] = v
			}
		}
		if createdVersions != nil {
			for i, v := range createdVersions.Val() {
				versions[missingVersions[i]] = v
			}
		}
	}
	generation := map[string]string{}
	for i, b := range buckets {
		v, ok := field(gens, i)
		if !ok {
			return "", nil, false, nil
		}
		generation[b] = v
	}
	if anyVersionExisted {
		// Never pair a bucket read in the second round trip with version keys
		// from the first: force the next read to revalidate once instead.
		for _, i := range missingBuckets {
			generation[buckets[i]] = unvalidatedGeneration
		}
	}
	out := make([]string, len(versions))
	for i := range versions {
		v, ok := field(versions, i)
		if !ok {
			return "", nil, false, nil
		}
		out[i] = v
	}
	return stringifyGenerationMap(generation), out, true, nil
}

func secs(n int) time.Duration { return time.Duration(n) * time.Second }

// jsLength is the length of a string in UTF-16 code units (data.length).
func jsLength(s string) int { return len(utf16.Encode([]rune(s))) }

// compressData mirrors #compressData.
func (p *RedisCachingProvider) compressData(data string) []byte {
	if jsLength(data) <= p.compressionThreshold {
		return append([]byte{0}, data...)
	}
	var buf bytes.Buffer
	buf.WriteByte(1)
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(data)); err != nil {
		return append([]byte{0}, data...)
	}
	if err := zw.Close(); err != nil {
		return append([]byte{0}, data...)
	}
	return buf.Bytes()
}

// decompressData mirrors #decompressData.
func decompressData(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	switch b[0] {
	case 0:
		return string(b[1:])
	case 1:
		zr, err := gzip.NewReader(bytes.NewReader(b[1:]))
		if err != nil {
			return string(b[1:])
		}
		out, err := io.ReadAll(zr)
		if err != nil {
			return string(b[1:])
		}
		return string(out)
	}
	return string(b)
}

func (p *RedisCachingProvider) parse(b []byte) (any, error) {
	return dal.DecodeOrderedJSON([]byte(decompressData(b)))
}

// Get mirrors get({ key, tags }).
func (p *RedisCachingProvider) Get(ctx context.Context, key string, tags []string) (any, error) {
	var out any
	var err error
	switch {
	case key != "":
		out, err = p.getByKey(ctx, p.keyName(key))
	case len(tags) > 0:
		out, err = p.getByTags(ctx, tags)
	}
	if err != nil {
		if isConnectionError(err) {
			p.logger.Warn(fmt.Sprintf("[redis-cache] Redis connection error during get operation, returning empty array to trigger fallback to original data source. Error: %s", err.Error()))
			return nil, nil
		}
		return nil, err
	}
	return out, nil
}

func (p *RedisCachingProvider) getByKey(ctx context.Context, keyName string) (any, error) {
	pipe := p.client.Pipeline()
	entryCmd := pipe.HMGet(ctx, keyName, "data", "fmt", "gen", "until", "w")
	gensCmd := pipe.HGetAll(ctx, p.generationsKey())
	if _, err := pipe.Exec(ctx); ignoreNil(err) != nil {
		return nil, err
	}
	entry, generations := entryCmd.Val(), gensCmd.Val()
	data, hasData := field(entry, 0)
	if format, _ := field(entry, 1); !hasData || format != entryFormat {
		return nil, nil
	}
	recorded, hasRecorded := field(entry, 2)
	until, _ := field(entry, 3)
	nonce, _ := field(entry, 4)
	// an entry without tags records an empty generation: it is always fresh
	untagged := hasRecorded && recorded == ""
	recordedMap := parseGenerationMap(recorded)
	bucketsMatch := recordedMap != nil
	for bucket, token := range recordedMap {
		if current, ok := generations[bucket]; !ok || current != token {
			bucketsMatch = false
			break
		}
	}
	if untagged || bucketsMatch && isBefore(until) {
		return p.parse([]byte(data))
	}

	meta, err := p.client.HMGet(ctx, keyName, "tags", "versions", "auto", "w").Result()
	if err != nil {
		return nil, err
	}
	// A concurrent set() rewrote the key between the two round trips: a miss,
	// without discarding the newer entry.
	if current, _ := field(meta, 3); nonce == "" || current != nonce {
		return nil, nil
	}
	tags, _ := field(meta, 0)
	versions, _ := field(meta, 1)
	auto, _ := field(meta, 2)
	isCurrent, err := p.areCurrent(ctx, []entryMetadata{parseMetadata(entryFormat, tags, versions, auto)})
	if err != nil {
		return nil, err
	}
	if !isCurrent[0] {
		p.discardEntries(ctx, []string{keyName})
		return nil, nil
	}
	if recordedMap != nil && !bucketsMatch {
		next := map[string]string{}
		for bucket := range recordedMap {
			if token, ok := generations[bucket]; ok {
				next[bucket] = token
			}
		}
		if len(next) == len(recordedMap) {
			go recordEntryGenerationScript.Run(context.WithoutCancel(ctx), p.client, []string{keyName}, stringifyGenerationMap(next), nonce)
		}
	}
	return p.parse([]byte(data))
}

// getByTags mirrors #getByTags: there is no index of entries per tag, so all
// the keys under the prefix are scanned in batches.
func (p *RedisCachingProvider) getByTags(ctx context.Context, tags []string) (any, error) {
	wanted := map[string]bool{}
	for _, t := range tags {
		wanted[p.hasher(t)] = true
	}
	seen := map[string]bool{}
	results := []any{}
	var cursor uint64
	for {
		scanned, next, err := p.client.Scan(ctx, cursor, p.keyNamePrefix+"*", entryScanBatchSize).Result()
		if err != nil {
			return nil, err
		}
		cursor = next
		var keyNames []string
		for _, k := range scanned {
			// SCAN can return a key more than once
			if !p.isInternalKey(k) && !seen[k] {
				seen[k] = true
				keyNames = append(keyNames, k)
			}
		}
		found, err := p.currentTagged(ctx, keyNames, wanted)
		if err != nil {
			return nil, err
		}
		results = append(results, found...)
		if cursor == 0 {
			return results, nil
		}
	}
}

// currentTagged returns the data of the current entries having a wanted tag
// and discards the outdated ones.
func (p *RedisCachingProvider) currentTagged(ctx context.Context, keyNames []string, wanted map[string]bool) ([]any, error) {
	if len(keyNames) == 0 {
		return nil, nil
	}
	metaPipe := p.client.Pipeline()
	metaCmds := make([]*redis.SliceCmd, len(keyNames))
	for i, k := range keyNames {
		metaCmds[i] = metaPipe.HMGet(ctx, k, "fmt", "tags", "versions", "auto")
	}
	// an error of one key (another type) only skips that key
	if _, err := metaPipe.Exec(ctx); err != nil && isConnectionError(err) {
		return nil, err
	}
	var candidates []string
	var metas []entryMetadata
	for i, cmd := range metaCmds {
		fields, err := cmd.Result()
		if err != nil {
			continue
		}
		format, _ := field(fields, 0)
		tags, _ := field(fields, 1)
		versions, _ := field(fields, 2)
		auto, _ := field(fields, 3)
		m := parseMetadata(format, tags, versions, auto)
		for _, t := range m.tags {
			if wanted[t] {
				candidates = append(candidates, keyNames[i])
				metas = append(metas, m)
				break
			}
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	current, err := p.areCurrent(ctx, metas)
	if err != nil {
		return nil, err
	}
	var outdated []string
	dataPipe := p.client.Pipeline()
	var dataCmds []*redis.StringCmd
	for i, k := range candidates {
		if current[i] {
			dataCmds = append(dataCmds, dataPipe.HGet(ctx, k, "data"))
		} else {
			outdated = append(outdated, k)
		}
	}
	p.discardEntries(ctx, outdated)
	if len(dataCmds) == 0 {
		return nil, nil
	}
	if _, err := dataPipe.Exec(ctx); err != nil && isConnectionError(err) {
		return nil, err
	}
	var out []any
	for _, cmd := range dataCmds {
		b, err := cmd.Bytes()
		if err != nil || len(b) == 0 {
			continue
		}
		v, err := p.parse(b)
		if err != nil {
			p.logger.Warn(fmt.Sprintf("[redis-cache] Skipping corrupted cache entry: %s", err.Error()))
			continue
		}
		if caching.Truthy(v) {
			out = append(out, v)
		}
	}
	return out, nil
}

// Set mirrors set({ key, data, ttl, tags, options }).
func (p *RedisCachingProvider) Set(ctx context.Context, o types.ProviderSetOptions) error {
	err := p.set(ctx, o)
	if err != nil && isConnectionError(err) {
		p.logger.Warn(fmt.Sprintf("[redis-cache] Redis connection error during set operation, relying on IORedis retry mechanism. Error: %s", err.Error()))
		return nil
	}
	return err
}

func (p *RedisCachingProvider) set(ctx context.Context, o types.ProviderSetOptions) error {
	keyName := p.keyName(o.Key)
	serialized, err := caching.JSONStringify(o.Data)
	if err != nil {
		return err
	}
	ttl := p.defaultTTL
	if o.TTL != nil {
		ttl = *o.TTL
	}
	auto := o.AutoInvalidate == nil || *o.AutoInvalidate
	hashedTags, buckets := []string{}, []string{}
	seenTag, seenBucket := map[string]bool{}, map[string]bool{}
	for _, t := range o.Tags {
		if h := p.hasher(t); !seenTag[h] {
			seenTag[h] = true
			hashedTags = append(hashedTags, h)
		}
		if b := p.generationBucket(t); !seenBucket[b] {
			seenBucket[b] = true
			buckets = append(buckets, b)
		}
	}
	generation, versions := "", []string{}
	if len(hashedTags) > 0 {
		var ok bool
		if generation, versions, ok, err = p.resolveVersions(ctx, buckets, hashedTags, auto, ttl); err != nil || !ok {
			return err
		}
	}
	tagsJSON, _ := json.Marshal(hashedTags)
	versionsJSON, _ := json.Marshal(versions)
	autoFlag := "0"
	if auto {
		autoFlag = "1"
	}
	// One HSET replaces every field, so a rewrite never keeps the previous
	// entry's tags or options
	pipe := p.client.Pipeline()
	pipe.HSet(ctx, keyName,
		"data", p.compressData(serialized),
		"fmt", entryFormat,
		"gen", generation,
		"until", freshUntil(versions),
		"w", newToken(),
		"tags", string(tagsJSON),
		"versions", string(versionsJSON),
		"auto", autoFlag,
	)
	if ttl != 0 {
		pipe.Expire(ctx, keyName, secs(ttl))
	} else {
		pipe.Persist(ctx, keyName)
	}
	_, err = pipe.Exec(ctx)
	return err
}

// Clear mirrors clear({ key, tags, options }).
func (p *RedisCachingProvider) Clear(ctx context.Context, o types.ProviderClearOptions) error {
	err := p.clear(ctx, o)
	if err != nil && isConnectionError(err) {
		p.logger.Warn(fmt.Sprintf("[redis-cache] Redis connection error during clear operation, relying on IORedis retry mechanism. Error: %s", err.Error()))
		return nil
	}
	return err
}

func (p *RedisCachingProvider) clear(ctx context.Context, o types.ProviderClearOptions) error {
	if o.Key != "" {
		return p.client.Unlink(ctx, p.keyName(o.Key)).Err()
	}
	if len(o.Tags) == 0 {
		return nil
	}
	for _, t := range o.Tags {
		if t == "*" {
			return p.Flush(ctx)
		}
	}
	if o.Options && (o.AutoInvalidate == nil || !*o.AutoInvalidate) {
		return nil
	}
	// A strategy clear (autoInvalidate) only rotates the versions checked by
	// auto-invalidating entries. An explicit clear (no options) rotates both,
	// so it also invalidates entries that opted out. The token carries its
	// key's expiry, so the key gets a new TTL.
	ttl := versionTTL(tagVersionMinTTL)
	keys := []string{p.generationsKey()}
	args := []any{newToken(), newVersionToken(ttl), ttl}
	seen := map[string]bool{}
	for _, t := range o.Tags {
		h := p.hasher(t)
		if seen[h] {
			continue
		}
		seen[h] = true
		bucket := p.generationBucket(t)
		keys = append(keys, p.versionKey(h, true))
		args = append(args, bucket)
		if !o.Options {
			keys = append(keys, p.versionKey(h, false))
			args = append(args, bucket)
		}
	}
	return rotateTagVersionsScript.Run(ctx, p.client, keys, args...).Err()
}

// Flush mirrors flush: every key with the prefix is unlinked.
func (p *RedisCachingProvider) Flush(ctx context.Context) error {
	var cursor uint64
	for {
		keys, next, err := p.client.Scan(ctx, cursor, p.keyNamePrefix+"*", 1000).Result()
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			if err := p.client.Unlink(ctx, keys...).Err(); err != nil {
				return err
			}
		}
		cursor = next
		if cursor == 0 {
			return nil
		}
	}
}
