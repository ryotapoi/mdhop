package platform

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestFgetattrlistACLDataOffsetIsRelativeToAttrreference(t *testing.T) {
	for _, tc := range []struct {
		name    string
		words   []uint32
		want    []byte
		wantErr bool
	}{
		{"payload after padding", []uint32{20, 12, 4, 0, 0x41414141}, []byte("AAAA"), false},
		{"empty attribute", []uint32{12, 0, 0}, nil, false},
		{"offset before payload area", []uint32{16, 4, 4, 0x41414141}, nil, true},
		{"payload beyond reported size", []uint32{12, 8, 4, 0x41414141}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buffer, err := binary.Append(nil, binary.NativeEndian, tc.words)
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeDarwinSetACL(buffer, "Note.md")
			if !bytes.Equal(got, tc.want) || (err != nil) != tc.wantErr {
				t.Fatalf("ACL = %q, error = %v, want %q with error=%v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
