package storageutil

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

var whitespaceRe = regexp.MustCompile(`\s+`)

// ContentHash is the dedup hash of content from source. Text is
// normalised (trimmed, lowercased, whitespace collapsed) so cosmetic
// differences dedup; binary content (blobref.NeedsBlob: invalid UTF-8 or
// a NUL byte) hashes over its exact bytes, because normalising would turn
// every invalid byte into U+FFFD and merge distinct binaries, a corrupted
// copy included.
//
// It is unkeyed: anyone can compute it for a guess. Content that is
// sealed is hashed with KeyedContentHash instead.
func ContentHash(rawContent, source string) string {
	h := sha256.Sum256([]byte(hashPayload(rawContent, source)))
	return hex.EncodeToString(h[:])
}

// KeyedContentHash is ContentHash taken as an HMAC-SHA256 under key:
// the dedup hash of sealed content, which says nothing about the
// plaintext to whoever lacks key.
func KeyedContentHash(key []byte, rawContent, source string) string {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte(hashPayload(rawContent, source))) // hash.Hash.Write never fails
	return hex.EncodeToString(m.Sum(nil))
}

func hashPayload(rawContent, source string) string {
	normalized := rawContent
	if !blobref.NeedsBlob(rawContent) {
		normalized = normalizeContent(rawContent)
	}
	return normalized + "\x00" + source
}

func normalizeContent(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ToLower(s)
	s = whitespaceRe.ReplaceAllString(s, " ")
	return s
}

// DraftContentHash is the dedup hash of a finished draft. A draft that
// names a forge identity (metadata forge + forge_id, set by the forge
// mappers) hashes over that identity, so re-submitting the same repository
// reinforces its object however its text has changed since; any other draft
// hashes over its raw content.
func DraftContentHash(rawContent, source string, metadata map[string]any) string {
	return ContentHash(draftHashInput(rawContent, metadata), source)
}

// KeyedDraftContentHash is DraftContentHash keyed as KeyedContentHash.
func KeyedDraftContentHash(key []byte, rawContent, source string, metadata map[string]any) string {
	return KeyedContentHash(key, draftHashInput(rawContent, metadata), source)
}

func draftHashInput(rawContent string, metadata map[string]any) string {
	forge, _ := metadata["forge"].(string)
	id, _ := metadata["forge_id"].(string)
	if forge != "" && id != "" {
		return "forge:" + forge + ":" + id
	}
	return rawContent
}

// HeldContentHash is the content hash an object takes in place of hash
// when an object its writer cannot see already holds hash: a one-way
// derivation, so a repeat of the content finds the writer's object
// through it, as a repeat of content no one holds finds it through hash,
// and the writer learns nothing of the hidden holder. It is keyed when
// hash is (KeyedContentHash), and says no more about the content.
func HeldContentHash(hash string) string {
	h := sha256.Sum256([]byte("held\x00" + hash))
	return hex.EncodeToString(h[:])
}

// HeldHashHops bounds how many derived hashes (HeldContentHash) a lookup
// follows past objects its caller cannot see; past it the content takes
// no hash.
const HeldHashHops = 8

type sealHashKeyCtx struct{}

// WithSealHashKey marks ctx as the run of a capture that is to be
// sealed, with key its content hash key: what the run hashes is hashed
// under key (KeyedContentHash), never in the plain.
func WithSealHashKey(ctx context.Context, key []byte) context.Context {
	return context.WithValue(ctx, sealHashKeyCtx{}, key)
}

// SealHashKey is the content hash key WithSealHashKey put on ctx, or nil
// when the run is not of a capture to be sealed.
func SealHashKey(ctx context.Context) []byte {
	key, _ := ctx.Value(sealHashKeyCtx{}).([]byte)
	return key
}
