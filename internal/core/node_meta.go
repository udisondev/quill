package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
)

// NodeMeta версия и размер.
const (
	NodeMetaVersion = 0x01
	NodeMetaSize    = 65
)

// NodeMeta offsets в бинарном формате.
const (
	nodeMetaOffsetVersion     = 0
	nodeMetaOffsetPubkey      = 1
	nodeMetaOffsetPort        = 33
	nodeMetaOffsetIPVersion   = 35
	nodeMetaOffsetIP          = 36
	nodeMetaOffsetConnections = 52
	nodeMetaOffsetMsgPerSec   = 56
	nodeMetaOffsetBytesPerSec = 60
	nodeMetaOffsetCPUPercent  = 64
)

// NodeMeta содержит метаданные ноды для gossip.
// Compact binary формат: 65 bytes.
//
// | Field       | Offset | Size | Description                      |
// |-------------|--------|------|----------------------------------|
// | Version     | 0      | 1    | Protocol version (0x01)          |
// | Pubkey      | 1      | 32   | ed25519 public key ноды          |
// | Port        | 33     | 2    | QUIC port (big-endian)           |
// | IPVersion   | 35     | 1    | 4 = IPv4, 6 = IPv6               |
// | IP          | 36     | 16   | IP address (IPv4-mapped для IPv4)|
// | Connections | 52     | 4    | Количество подключений (uint32)  |
// | MsgPerSec   | 56     | 4    | Сообщений/сек * 100 (uint32)     |
// | BytesPerSec | 60     | 4    | KB/sec (uint32)                  |
// | CPUPercent  | 64     | 1    | CPU% (0-100)                     |
type NodeMeta struct {
	Version     uint8
	Pubkey      [32]byte
	Port        uint16
	IPVersion   uint8
	IP          [16]byte
	Connections uint32
	MsgPerSec   uint32
	BytesPerSec uint32
	CPUPercent  uint8
}

// NodeLoad содержит метрики нагрузки ноды.
type NodeLoad struct {
	Connections uint32
	MsgPerSec   float64
	BytesPerSec uint32
	CPUPercent  uint8
}

// Ошибки декодирования NodeMeta.
var (
	ErrNodeMetaTooShort       = errors.New("node meta too short")
	ErrNodeMetaInvalidVersion = errors.New("invalid node meta version")
	ErrNodeMetaInvalidIP      = errors.New("invalid IP version in node meta")
)

// NewNodeMeta создаёт NodeMeta с текущей версией протокола.
func NewNodeMeta(pubkey [32]byte, ip net.IP, port uint16) *NodeMeta {
	meta := &NodeMeta{
		Version: NodeMetaVersion,
		Pubkey:  pubkey,
		Port:    port,
	}

	meta.setIP(ip)
	return meta
}

// setIP устанавливает IP адрес с определением версии.
func (m *NodeMeta) setIP(ip net.IP) {
	if ip4 := ip.To4(); ip4 != nil {
		m.IPVersion = 4
		// IPv4-mapped IPv6: ::ffff:x.x.x.x
		copy(m.IP[10:12], []byte{0xff, 0xff})
		copy(m.IP[12:16], ip4)
	} else if ip6 := ip.To16(); ip6 != nil {
		m.IPVersion = 6
		copy(m.IP[:], ip6)
	}
}

// Encode сериализует NodeMeta в бинарный формат.
// Возвращает slice размером NodeMetaSize (65 bytes).
func (m *NodeMeta) Encode() []byte {
	buf := make([]byte, NodeMetaSize)

	buf[nodeMetaOffsetVersion] = m.Version
	copy(buf[nodeMetaOffsetPubkey:nodeMetaOffsetPubkey+32], m.Pubkey[:])
	binary.BigEndian.PutUint16(buf[nodeMetaOffsetPort:], m.Port)
	buf[nodeMetaOffsetIPVersion] = m.IPVersion
	copy(buf[nodeMetaOffsetIP:nodeMetaOffsetIP+16], m.IP[:])
	binary.BigEndian.PutUint32(buf[nodeMetaOffsetConnections:], m.Connections)
	binary.BigEndian.PutUint32(buf[nodeMetaOffsetMsgPerSec:], m.MsgPerSec)
	binary.BigEndian.PutUint32(buf[nodeMetaOffsetBytesPerSec:], m.BytesPerSec)
	buf[nodeMetaOffsetCPUPercent] = m.CPUPercent

	return buf
}

// DecodeNodeMeta десериализует NodeMeta из бинарного формата.
func DecodeNodeMeta(data []byte) (*NodeMeta, error) {
	if len(data) < NodeMetaSize {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrNodeMetaTooShort, len(data), NodeMetaSize)
	}

	version := data[nodeMetaOffsetVersion]
	if version != NodeMetaVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrNodeMetaInvalidVersion, version, NodeMetaVersion)
	}

	ipVersion := data[nodeMetaOffsetIPVersion]
	if ipVersion != 4 && ipVersion != 6 {
		return nil, fmt.Errorf("%w: got %d", ErrNodeMetaInvalidIP, ipVersion)
	}

	meta := &NodeMeta{
		Version:     version,
		Port:        binary.BigEndian.Uint16(data[nodeMetaOffsetPort:]),
		IPVersion:   ipVersion,
		Connections: binary.BigEndian.Uint32(data[nodeMetaOffsetConnections:]),
		MsgPerSec:   binary.BigEndian.Uint32(data[nodeMetaOffsetMsgPerSec:]),
		BytesPerSec: binary.BigEndian.Uint32(data[nodeMetaOffsetBytesPerSec:]),
		CPUPercent:  data[nodeMetaOffsetCPUPercent],
	}

	copy(meta.Pubkey[:], data[nodeMetaOffsetPubkey:nodeMetaOffsetPubkey+32])
	copy(meta.IP[:], data[nodeMetaOffsetIP:nodeMetaOffsetIP+16])

	return meta, nil
}

// GetIP возвращает IP адрес.
func (m *NodeMeta) GetIP() net.IP {
	if m.IPVersion == 4 {
		// IPv4-mapped: последние 4 байта
		return net.IP(m.IP[12:16])
	}
	return net.IP(m.IP[:])
}

// Address возвращает адрес в формате "host:port".
func (m *NodeMeta) Address() string {
	ip := m.GetIP()
	return net.JoinHostPort(ip.String(), fmt.Sprintf("%d", m.Port))
}

// Load возвращает метрики нагрузки.
func (m *NodeMeta) Load() NodeLoad {
	return NodeLoad{
		Connections: m.Connections,
		MsgPerSec:   float64(m.MsgPerSec) / 100.0,
		BytesPerSec: m.BytesPerSec,
		CPUPercent:  m.CPUPercent,
	}
}

// SetLoad устанавливает метрики нагрузки.
func (m *NodeMeta) SetLoad(load NodeLoad) {
	m.Connections = load.Connections
	m.MsgPerSec = uint32(load.MsgPerSec * 100)
	m.BytesPerSec = load.BytesPerSec
	m.CPUPercent = load.CPUPercent
}

// GetPubkey возвращает публичный ключ как slice.
func (m *NodeMeta) GetPubkey() []byte {
	return m.Pubkey[:]
}
