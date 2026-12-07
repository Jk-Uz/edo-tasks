#!/bin/bash
# Build and push the image. Args: REGISTRY IMAGETAG PROJECT
# Same as urban-concil-application-api's script; the Dockerfile is deploy/Dockerfile.
set -euo pipefail

PROJECT=`echo ${3//./} | tr '[:upper:]' '[:lower:]'`
IMAGE_NAME=`echo $1/${PROJECT}:$2`

docker build \
  --build-arg GO_IMAGE="${GO_IMAGE:-golang:1.26-alpine}" \
  --build-arg RUNTIME_IMAGE="${RUNTIME_IMAGE:-alpine:3.22}" \
  --build-arg GOPROXY="${GOPROXY:-https://proxy.golang.org,direct}" \
  -f deploy/Dockerfile -t $PROJECT .
docker tag $PROJECT $IMAGE_NAME
docker push $IMAGE_NAME
