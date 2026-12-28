// Package peerschema holds the snapshot of dundpeer's request registry:
// its test renders every declared peer type (names, classes, resend
// rules, each struct's JSON fields and types) and compares it to
// schema.txt. A change to a type fails the test until the file is
// regenerated, so the change is a reviewed diff. The test imports each
// package that declares a peer type.
package peerschema
