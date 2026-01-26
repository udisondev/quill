#!/usr/bin/env bash
set -euo pipefail

# Количество нод (по умолчанию 3)
N=${1:-3}
CERTS_DIR=".dev/certs"

echo "Generating TLS certificates for $N nodes..."

# Создаём директорию для сертификатов
mkdir -p "$CERTS_DIR"

# Проверяем наличие mkcert
if command -v mkcert &> /dev/null; then
    echo "Using mkcert (trusted by system)"

    # Устанавливаем локальный CA (если ещё не установлен)
    mkcert -install

    # Копируем CA в .dev/certs
    CAROOT=$(mkcert -CAROOT)
    cp "$CAROOT/rootCA.pem" "$CERTS_DIR/cluster-ca.crt"

    echo "✓ Cluster CA copied to $CERTS_DIR/cluster-ca.crt"

    # Генерируем сертификаты для каждой ноды
    for i in $(seq 1 "$N"); do
        echo "Generating certificate for node-$i..."
        mkcert \
            -cert-file "$CERTS_DIR/node-$i.crt" \
            -key-file "$CERTS_DIR/node-$i.key" \
            node-$i localhost 127.0.0.1 ::1
    done

    echo "✓ Generated $N node certificates with mkcert"
else
    echo "mkcert not found, using openssl (self-signed)"

    # Генерируем CA
    echo "Generating Cluster CA..."
    openssl req -x509 -newkey rsa:4096 \
        -keyout "$CERTS_DIR/cluster-ca-key.pem" \
        -out "$CERTS_DIR/cluster-ca.crt" \
        -days 365 -nodes \
        -subj "/CN=Quill Dev Cluster CA"

    echo "✓ Cluster CA generated"

    # Генерируем сертификаты для каждой ноды
    for i in $(seq 1 "$N"); do
        echo "Generating certificate for node-$i..."

        # Приватный ключ
        openssl genrsa -out "$CERTS_DIR/node-$i.key" 2048

        # CSR с CN=node-$i
        openssl req -new \
            -key "$CERTS_DIR/node-$i.key" \
            -out "$CERTS_DIR/node-$i.csr" \
            -subj "/CN=node-$i"

        # Создаём SAN extension file
        cat > "$CERTS_DIR/node-$i.ext" <<EOF
subjectAltName = DNS:node-$i,DNS:localhost,IP:127.0.0.1,IP:0:0:0:0:0:0:0:1
EOF

        # Подписываем через CA
        openssl x509 -req \
            -in "$CERTS_DIR/node-$i.csr" \
            -CA "$CERTS_DIR/cluster-ca.crt" \
            -CAkey "$CERTS_DIR/cluster-ca-key.pem" \
            -CAcreateserial \
            -out "$CERTS_DIR/node-$i.crt" \
            -days 365 \
            -extfile "$CERTS_DIR/node-$i.ext"

        # Удаляем временные файлы
        rm -f "$CERTS_DIR/node-$i.csr" "$CERTS_DIR/node-$i.ext"
    done

    echo "✓ Generated $N node certificates with openssl"
fi

echo ""
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "✓ Certificates generated in $CERTS_DIR/"
echo ""
echo "Files:"
echo "  - cluster-ca.crt        (CA certificate)"
for i in $(seq 1 "$N"); do
    echo "  - node-$i.crt, node-$i.key  (CN=node-$i)"
done
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
