package cluster

import "errors"

var (
	// ErrClusterAlreadyStarted возвращается при попытке создать кластер повторно.
	ErrClusterAlreadyStarted = errors.New("cluster already started")

	// ErrClusterNotStarted возвращается при попытке операции на незапущенном кластере.
	ErrClusterNotStarted = errors.New("cluster not started")

	// ErrClusterShutdown возвращается при попытке операции на остановленном кластере.
	ErrClusterShutdown = errors.New("cluster is shutdown")

	// ErrNoSeedNodes возвращается когда не указаны seed ноды для join.
	ErrNoSeedNodes = errors.New("no seed nodes provided")

	// ErrJoinFailed возвращается когда не удалось присоединиться к кластеру.
	ErrJoinFailed = errors.New("join failed")

	// ErrEmptyNodeID возвращается когда не указан NodeID.
	ErrEmptyNodeID = errors.New("node ID is required")

	// ErrEmptyBindAddr возвращается когда не указан BindAddr.
	ErrEmptyBindAddr = errors.New("bind address is required")

	// ErrInvalidBindPort возвращается когда порт невалиден.
	ErrInvalidBindPort = errors.New("bind port must be positive")

	// ErrNilPrivateKey возвращается когда не указан приватный ключ.
	ErrNilPrivateKey = errors.New("private key is required")

	// ErrUnknownNode возвращается когда нода-источник события неизвестна.
	ErrUnknownNode = errors.New("unknown node")

	// ErrRateLimitExceeded возвращается когда превышен rate limit.
	ErrRateLimitExceeded = errors.New("rate limit exceeded")

	// ErrEmptyEncryptionKey возвращается когда primary ключ не задан.
	ErrEmptyEncryptionKey = errors.New("encryption key is empty")

	// ErrKeyAlreadyExists возвращается при попытке добавить существующий ключ.
	ErrKeyAlreadyExists = errors.New("encryption key already exists")

	// ErrKeyNotFound возвращается при попытке удалить несуществующий ключ.
	ErrKeyNotFound = errors.New("encryption key not found")

	// ErrCannotRemovePrimaryKey возвращается при попытке удалить primary ключ.
	ErrCannotRemovePrimaryKey = errors.New("cannot remove primary encryption key")

	// ErrNilTLSProvider возвращается когда TLS provider не задан.
	ErrNilTLSProvider = errors.New("TLS provider is required")

	// ErrEncryptionNotConfigured возвращается когда шифрование не настроено.
	ErrEncryptionNotConfigured = errors.New("encryption not configured")

	// ErrKeyringNotEnabled возвращается когда keyring не включён в memberlist.
	ErrKeyringNotEnabled = errors.New("keyring not enabled")

	// ErrNodeMetaTooShort возвращается когда NodeMeta слишком короткая.
	ErrNodeMetaTooShort = errors.New("node meta too short")

	// ErrNodeMetaInvalidVersion возвращается когда версия NodeMeta невалидна.
	ErrNodeMetaInvalidVersion = errors.New("invalid node meta version")

	// ErrNodeMetaInvalidIP возвращается когда IP версия в NodeMeta невалидна.
	ErrNodeMetaInvalidIP = errors.New("invalid IP version in node meta")
)
