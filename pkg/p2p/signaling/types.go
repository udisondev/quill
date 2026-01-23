package signaling

import (
	pb "github.com/quill-im/quill/pkg/core/proto/v1"
)

// SignedOffer обёртка над pb.SignedOffer с дополнительными методами.
type SignedOffer struct {
	*pb.SignedOffer
}

// NewSignedOffer создаёт SignedOffer из protobuf.
func NewSignedOffer(pb *pb.SignedOffer) *SignedOffer {
	return &SignedOffer{SignedOffer: pb}
}

// Fingerprint возвращает DTLS fingerprint.
func (o *SignedOffer) Fingerprint() []byte {
	if o.SignedOffer == nil {
		return nil
	}
	return o.DtlsFingerprint
}

// SDP возвращает SDP строку.
func (o *SignedOffer) SDP() string {
	if o.SignedOffer == nil {
		return ""
	}
	return o.Sdp
}

// Sig возвращает подпись.
func (o *SignedOffer) Sig() []byte {
	if o.SignedOffer == nil {
		return nil
	}
	return o.Signature
}

// Proto возвращает protobuf представление.
func (o *SignedOffer) Proto() *pb.SignedOffer {
	return o.SignedOffer
}

// SignedAnswer обёртка над pb.SignedAnswer с дополнительными методами.
type SignedAnswer struct {
	*pb.SignedAnswer
}

// NewSignedAnswer создаёт SignedAnswer из protobuf.
func NewSignedAnswer(pb *pb.SignedAnswer) *SignedAnswer {
	return &SignedAnswer{SignedAnswer: pb}
}

// Fingerprint возвращает DTLS fingerprint.
func (a *SignedAnswer) Fingerprint() []byte {
	if a.SignedAnswer == nil {
		return nil
	}
	return a.DtlsFingerprint
}

// SDP возвращает SDP строку.
func (a *SignedAnswer) SDP() string {
	if a.SignedAnswer == nil {
		return ""
	}
	return a.Sdp
}

// Sig возвращает подпись.
func (a *SignedAnswer) Sig() []byte {
	if a.SignedAnswer == nil {
		return nil
	}
	return a.Signature
}

// Proto возвращает protobuf представление.
func (a *SignedAnswer) Proto() *pb.SignedAnswer {
	return a.SignedAnswer
}

// ICECandidate обёртка над pb.ICECandidate.
type ICECandidate struct {
	*pb.ICECandidate
}

// NewICECandidate создаёт ICECandidate из protobuf.
func NewICECandidate(pb *pb.ICECandidate) *ICECandidate {
	return &ICECandidate{ICECandidate: pb}
}

// Proto возвращает protobuf представление.
func (c *ICECandidate) Proto() *pb.ICECandidate {
	return c.ICECandidate
}
