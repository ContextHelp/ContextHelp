package storage

// ObjectPatchWrite is one object patch as ObjectStore.Patch writes it:
// every part it carries, or none of them.
type ObjectPatchWrite struct {
	// Object, when set, is written over the stored row as Update writes
	// it (the metadata, the note); its ID is the patched object's.
	Object *KnowledgeObject
	// Stance, when set, changes the stance as SetStance does, its
	// history entry included. Its IfVersion is not read.
	Stance *StanceUpdate
	// HighlightColor, when set, changes the highlight colour as
	// SetHighlightColor does. Its IfVersion is not read.
	HighlightColor *HighlightColorUpdate
	// IfVersion, when positive, conditions the whole patch: unless the
	// object's version is still IfVersion when the transaction reads it,
	// ErrObjectChanged and nothing is written.
	IfVersion int64
}

// ObjectPatchResult is what ObjectStore.Patch wrote.
type ObjectPatchResult struct {
	// Written reports that anything was: the object part, or a stance
	// or a colour that changed.
	Written bool
	// StanceChanged reports a stance written (and its history entry).
	StanceChanged bool
	// HighlightColorChanged reports a colour written.
	HighlightColorChanged bool
}
