// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" //nolint:gosec // the format asks for it, to read files
	"crypto/rc4" //nolint:gosec // the format asks for it, to read files
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
)

// ErrPassword is a file that does not open without a password.
var ErrPassword = errors.New("it needs a password")

// lock is a reason why a file cannot be decrypted, in words that can follow
// "encrypted: ".
type lock struct {
	reason string
	kind   error // for errors.Is
}

func (l *lock) Error() string { return l.reason }
func (l *lock) Unwrap() error { return l.kind }

func strange(format string, args ...any) error {
	return &lock{fmt.Sprintf(format, args...) + " is not supported", ErrUnsupported}
}

// short is a name of the file for a message, whatever its length.
func short(n name) string {
	if len(n) > 40 {
		n = n[:40] + "…"
	}
	return fmt.Sprintf("%q", string(n))
}

// method is how texts or streams are encrypted.
type method uint8

const (
	plain    method = iota
	rc4Each         // RC4, with a key for each object
	aesEach         // AES, with a key for each object
	aesWhole        // AES, with the key of the file
)

// keys is what it takes to read an encrypted file.
type keys struct {
	file           []byte
	texts, streams method
	named          map[name]method // for streams that name theirs
	mayCopy        bool
}

// padding stands for a password of no letters.
var padding = []byte("\x28\xBF\x4E\x5E\x4E\x75\x8A\x41\x64\x00\x4E\x56\xFF\xFA\x01\x08\x2E\x2E\x00\xB6\xD0\x68\x3E\x80\x2F\x0C\xA9\xFE\x64\x53\x69\x7A")

// unlock looks for the keys of an encrypted file, without a password. If there
// are none, Locked says why. It comes after the tables, and before anything
// else is read.
func (f *File) unlock(ctx context.Context) {
	f.Encrypted = f.trailer["Encrypt"] != nil
	// A reference to nothing is as good as none, if nothing got lost.
	if r, ok := f.trailer["Encrypt"].(ref); ok && f.load(ctx, r.num) == nil && !f.Damaged && !f.Rebuilt {
		f.Encrypted = false
	}
	if !f.Encrypted {
		return
	}
	f.keys, f.Locked = f.findKeys(ctx)
	// What was read so far was not decrypted.
	f.objects, f.packs, f.held = map[int]object{}, map[int]*pack{}, 0
}

func (f *File) findKeys(ctx context.Context) (*keys, error) {
	d := f.dict(ctx, f.trailer["Encrypt"])
	if d == nil {
		return nil, &lock{"the part that says how cannot be read", ErrDamaged}
	}
	number := func(d dict, key name, otherwise int64) int64 {
		if n, ok := f.resolve(ctx, d[key]).(int64); ok {
			return n
		}
		return otherwise
	}
	str := func(o object) []byte {
		s, _ := f.resolve(ctx, o).(text)
		return s
	}
	if h, _ := f.resolve(ctx, d["Filter"]).(name); h != "Standard" {
		return nil, strange("encryption by %s", short(h))
	}
	version, revision := number(d, "V", 0), number(d, "R", 0)
	flags := uint32(number(d, "P", 0)) //nolint:gosec // 32 bits, written with a sign or without
	k := &keys{mayCopy: flags&(1<<4) != 0}
	switch version {
	case 1, 2:
		k.texts, k.streams = rc4Each, rc4Each
	case 4, 5:
		if err := f.methods(ctx, d, k, version); err != nil {
			return nil, err
		}
	default:
		return nil, strange("encryption version %d", version)
	}
	owner, user, id := str(d["O"]), str(d["U"]), f.array(ctx, f.trailer["ID"])
	switch {
	case version == 5 && (revision == 5 || revision == 6):
		k.file = newKey(owner, user, str(d["OE"]), str(d["UE"]), revision)
	case version < 5 && revision >= 2 && revision <= 4:
		first := []byte(nil)
		if len(id) > 0 {
			first = str(id[0])
		}
		metadata, given := f.resolve(ctx, d["EncryptMetadata"]).(bool)
		// Files give the length of the key in bits or in bytes, in one of two
		// places, or wrong. The one that fits is right.
		for size := 16; size >= 5 && k.file == nil; size-- {
			k.file = oldKey(owner, user, first, flags, revision, size, metadata || !given)
		}
	default:
		return nil, strange("encryption version %d, revision %d", version, revision)
	}
	switch {
	case k.file != nil:
	case k.texts == plain && k.streams == plain: // only the attached files are encrypted
		k.named = map[name]method{"Identity": plain}
	case version < 5 && len(id) == 0:
		return nil, &lock{"it needs a password, or a part of it is missing", ErrDamaged}
	default:
		return nil, ErrPassword
	}
	return k, nil
}

// methods reads which methods the file has for its texts and streams.
func (f *File) methods(ctx context.Context, d dict, k *keys, version int64) error {
	k.named = map[name]method{"Identity": plain}
	filters := f.dict(ctx, d["CF"])
	for _, v := range []struct {
		to  *method
		key name
	}{{&k.streams, "StmF"}, {&k.texts, "StrF"}} {
		n, ok := f.resolve(ctx, d[v.key]).(name)
		if !ok || n == "Identity" {
			continue
		}
		m, err := f.method(ctx, filters, n, version)
		if err != nil {
			return err
		}
		*v.to = m
	}
	for n := range filters {
		if m, err := f.method(ctx, filters, n, version); err == nil && n != "Identity" {
			k.named[n] = m
		}
	}
	return nil
}

func (f *File) method(ctx context.Context, filters dict, n name, version int64) (method, error) {
	switch cfm, _ := f.resolve(ctx, f.dict(ctx, filters[n])["CFM"]).(name); {
	case cfm == "V2" && version == 4:
		return rc4Each, nil
	case cfm == "AESV2" && version == 4:
		return aesEach, nil
	case cfm == "AESV3" && version == 5:
		return aesWhole, nil
	default:
		return plain, strange("encryption method %s", short(cfm))
	}
}

// oldKey makes the key of a file up to revision 4, or nil if it needs a
// password.
func oldKey(owner, user, id []byte, flags uint32, revision int64, size int, metadata bool) []byte {
	if len(owner) < 32 || len(user) < 32 {
		return nil
	}
	h := md5.New()
	h.Write(padding)
	h.Write(owner[:32])
	h.Write(binary.LittleEndian.AppendUint32(nil, flags))
	h.Write(id)
	if revision == 4 && !metadata {
		h.Write([]byte{0xff, 0xff, 0xff, 0xff})
	}
	key := h.Sum(nil)
	if revision == 2 {
		if key = key[:5]; !bytes.Equal(rc4Of(key, padding), user[:32]) {
			return nil
		}
		return key
	}
	for range 50 {
		sum := md5.Sum(key[:size])
		key = sum[:]
	}
	key = key[:size]
	sum := md5.Sum(append(bytes.Clone(padding), id...))
	check := sum[:]
	for i := range 20 {
		turn := bytes.Clone(key)
		for j := range turn {
			turn[j] ^= byte(i)
		}
		check = rc4Of(turn, check)
	}
	if !bytes.Equal(check, user[:16]) { // the rest is arbitrary
		return nil
	}
	return key
}

// newKey finds the key of a file of revision 5 or 6, or nil if it needs a
// password. Both the password to read and that of the owner may be empty.
func newKey(owner, user, ownerKey, userKey []byte, revision int64) []byte {
	if len(user) < 48 || len(owner) < 48 {
		return nil
	}
	user = user[:48]
	for _, v := range []struct{ check, sealed, more []byte }{{user, userKey, nil}, {owner[:48], ownerKey, user}} {
		if len(v.sealed) < 32 || !bytes.Equal(newHash(v.check[32:40], v.more, revision), v.check[:32]) {
			continue
		}
		out := make([]byte, 32)
		cipher.NewCBCDecrypter(aesOf(newHash(v.check[40:48], v.more, revision)), make([]byte, aes.BlockSize)).CryptBlocks(out, v.sealed[:32])
		return out
	}
	return nil
}

// newHash is the hash of an empty password. more is empty, or 48 bytes.
func newHash(salt, more []byte, revision int64) []byte {
	sum := sha256.Sum256(append(bytes.Clone(salt), more...))
	k := sum[:]
	if revision == 5 {
		return k
	}
	for i := 1; ; i++ { // it ends after 288 rounds at most
		block := bytes.Repeat(append(bytes.Clone(k), more...), 64)
		cipher.NewCBCEncrypter(aesOf(k[:16]), k[16:32]).CryptBlocks(block, block)
		rest := 0
		for _, c := range block[:16] { // the number that they are, modulo 3: 256 leaves 1
			rest += int(c)
		}
		switch rest % 3 {
		case 0:
			s := sha256.Sum256(block)
			k = s[:]
		case 1:
			s := sha512.Sum384(block)
			k = s[:]
		default:
			s := sha512.Sum512(block)
			k = s[:]
		}
		if i >= 64 && int(block[len(block)-1]) <= i-32 {
			return k[:32]
		}
	}
}

func rc4Of(key, data []byte) []byte {
	c, err := rc4.NewCipher(key)
	if err != nil {
		panic(fmt.Sprintf("a key of %d bytes", len(key))) // it has 5 to 16
	}
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out
}

func aesOf(key []byte) cipher.Block {
	c, err := aes.NewCipher(key)
	if err != nil {
		panic(fmt.Sprintf("a key of %d bytes", len(key))) // it has 16 or 32
	}
	return c
}

// key is the one for an object.
func (k *keys) key(m method, r ref) []byte {
	if m != rc4Each && m != aesEach {
		return k.file
	}
	h := md5.New()
	h.Write(k.file)
	h.Write([]byte{byte(r.num), byte(r.num >> 8), byte(r.num >> 16), byte(r.gen), byte(r.gen >> 8)})
	if m == aesEach {
		h.Write([]byte("sAlT"))
	}
	return h.Sum(nil)[:min(len(k.file)+5, 16)]
}

// decrypt gives what data was before it was encrypted. whole is false if the
// end is missing.
func decrypt(m method, key, data []byte) (out []byte, whole bool) {
	if len(data) == 0 {
		return nil, true
	}
	switch m {
	case rc4Each:
		return rc4Of(key, data), true
	case aesEach, aesWhole:
		if len(data) == aes.BlockSize { // a start value, and nothing after it
			return nil, true
		}
		n := len(data) / aes.BlockSize * aes.BlockSize
		// There are the start value and one block at least. A file may ask for a
		// key that AES does not have.
		if n < 2*aes.BlockSize || len(key) < 16 {
			return nil, false
		}
		out = make([]byte, n-aes.BlockSize)
		cipher.NewCBCDecrypter(aesOf(key), data[:aes.BlockSize]).CryptBlocks(out, data[aes.BlockSize:n])
		pad := int(out[len(out)-1])
		if len(bytes.Trim(data[n:], "\r\n")) > 0 || pad == 0 || pad > aes.BlockSize { // the length may count the end of the line
			return out, false
		}
		return out[:len(out)-pad], true
	case plain:
	}
	return data, true
}

// decryptTexts decrypts the texts in an object, in place.
func (f *File) decryptTexts(ctx context.Context, o object, r ref) object {
	key, n := f.keys.key(f.keys.texts, r), 0
	var walk func(object) object
	walk = func(o object) object {
		if n++; n%checkAt == 0 {
			f.halt(ctx.Err())
		}
		if f.stop != nil {
			return nil
		}
		switch o := o.(type) {
		case text:
			s, whole := decrypt(f.keys.texts, key, o)
			f.Damaged = f.Damaged || !whole
			return text(s)
		case array:
			for i, v := range o {
				o[i] = walk(v)
			}
		case dict:
			for k, v := range o {
				if k == "Contents" && o["ByteRange"] != nil { // a signature is not encrypted
					continue
				}
				o[k] = walk(v)
			}
		}
		return o
	}
	return walk(o)
}
