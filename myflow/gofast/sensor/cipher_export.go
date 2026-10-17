package sensor

// cipher_export.go exposes the v3 sensor's cipher primitives to sibling packages.
//
// Akamai's SBSD payload (the second script's {"body": ...} POSTs) uses EXACTLY the same substitution cipher
// and the same comma-piece transpose as the sensor — same alphabet, same LCG constants, same quote
// pass-through (recovered 2026-09-29: 831 of 831 characters of a tapped SBSD message match, and all six real
// captured bodies decode to valid JSON). Rather than copy the primitives, the sbsd package uses these, so
// there is one implementation to keep right.

// EncryptSub is the v3 substitution cipher: data -> ciphertext under key.
func EncryptSub(data string, key int) string { return encryptSub(data, key) }

// DecryptSub inverts EncryptSub.
func DecryptSub(data string, key int) string { return decryptSub(data, key) }

// Transpose shuffles the sep-separated pieces of s with the seed's LCG swaps.
func Transpose(s, sep string, seed int) string { return transpose(s, sep, seed) }

// InvTranspose inverts Transpose for the same (sep, seed).
func InvTranspose(s, sep string, seed int) string { return invTranspose(s, sep, seed) }

// LCGAdvance is one step of the shared keystream (key*65793 + 4282663, 23 bits), for callers that search the
// transpose seed space without materialising the permuted string (sbsd.Learn).
func LCGAdvance(k int) int { return advance(k) }
