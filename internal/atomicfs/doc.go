// Package atomicfs applies verified groups of regular-file changes.
//
// A Batch is a one-shot transaction. Guard records an expected file state (or
// expected absence), Write stages and verifies new content in the target
// directory, and Delete records removal of an expected file. Target paths must
// be unique within a batch.
//
// Commit first verifies every precondition and staged write. It then ignores
// context cancellation, creates verified rollback copies, applies mutations in
// deterministic path order, and verifies the final target set. Any failure
// before final verification triggers rollback to the original target set.
// Write creates a missing parent chain with mode 0755 after validating the
// nearest existing ancestors; newly created empty directories are removed if
// the batch is abandoned or rolled back.
// Call Close when abandoning a batch; Close is idempotent and removes staged
// artifacts.
package atomicfs
