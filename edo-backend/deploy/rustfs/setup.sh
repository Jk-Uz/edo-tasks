#!/bin/sh
# Creates the edo bucket, the backend's own RustFS user and its policy, with the MinIO client
# (mc) against RustFS's MinIO-compatible admin API. Safe to run again.
#   RUSTFS_URL         e.g. http://rustfs:9000
#   RUSTFS_ROOT_USER / RUSTFS_ROOT_PASSWORD   the root key, used only here
#   EDO_S3_ACCESS_KEY / EDO_S3_SECRET_KEY     the backend's key (no "/" in the access key)
#   BUCKET (default urbanlab-edo-files)
set -eu
BUCKET="${BUCKET:-urbanlab-edo-files}"
POLICY_FILE="${POLICY_FILE:-/rustfs/edo-policy.json}"

mc alias set rustfs "$RUSTFS_URL" "$RUSTFS_ROOT_USER" "$RUSTFS_ROOT_PASSWORD"
mc mb --ignore-existing "rustfs/$BUCKET"
mc anonymous set none "rustfs/$BUCKET"   # private: no anonymous access

sed "s/urbanlab-edo-files/$BUCKET/g" "$POLICY_FILE" > /tmp/edo-policy.json
mc admin policy create rustfs edo-backend /tmp/edo-policy.json
mc admin user add rustfs "$EDO_S3_ACCESS_KEY" "$EDO_S3_SECRET_KEY"
mc admin policy attach rustfs edo-backend --user "$EDO_S3_ACCESS_KEY" || true # already attached
echo "rustfs: bucket $BUCKET, user $EDO_S3_ACCESS_KEY with policy edo-backend"
