package providers

// queryPrefixer is an embedding provider that knows how its model wants a
// question.
type queryPrefixer interface{ QueryPrefix() (string, bool) }

// QueryPrefix is how p's model takes a question: ok means whole, behind
// prefix (which may be empty). Without ok, nothing is known about the model.
// Stored content never takes the prefix.
func QueryPrefix(p EmbeddingProvider) (prefix string, ok bool) {
	if q, is := p.(queryPrefixer); is {
		return q.QueryPrefix()
	}
	return "", false
}
