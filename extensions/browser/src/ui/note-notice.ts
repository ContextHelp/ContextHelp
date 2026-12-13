/**
 * Who can read a capture note, said next to every note field (spec FR-16,
 * NFR-1): the owner's wording only when the worker says the caller is the
 * owner; the restricted wording otherwise, unknown and errors included.
 */

/** The note notice for the owner's credential: no one else reads the note. */
export const OWNER_NOTE_NOTICE = 'notes are private to you';

/**
 * The note notice for any other credential, and while the caller is unknown:
 * true for every caller, since the owner reads notes a restricted principal
 * writes, the people the owner shares with do not, and the writer does not get
 * the note back.
 */
export const RESTRICTED_NOTE_NOTICE =
  "the server owner can read your notes; people they share with cannot. you won't see it again";

/** The notice for a caller the worker did or did not confirm as the owner. */
export const noteNotice = (owner: boolean): string => (owner ? OWNER_NOTE_NOTICE : RESTRICTED_NOTE_NOTICE);

/**
 * Under a note typed as an inbox item (the panel's Note tab, the
 * capture-mode toolbar's Note): it is the item, shared as the item is.
 */
export const INBOX_TEXT_NOTICE = 'Saved as the inbox item; people it is shared with can read it.';
