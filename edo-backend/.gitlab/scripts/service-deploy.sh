#!/bin/bash
# Docker Swarm deploy over SSH, as in urban-concil-application-api: copies the compose file to
# the server and runs docker stack deploy with the secrets from the CI/CD variables.
# Args: SERVER SSH_KEY USER ENV IMAGETAG REGISTRY PROJECT
set -eo pipefail

PROJECT=`echo ${7//./} | tr '[:upper:]' '[:lower:]'`

PREFIX="stg"
if test "$4" = "Production"; then
  PREFIX="live"
fi

FOLDER=`echo ${PREFIX}-${PROJECT}`
IMAGE_NAME=`echo $6/${PROJECT}:$5`

mkdir -p ~/.ssh
chmod 700 ~/.ssh
eval $(ssh-agent -s)
echo -e "Host *\n\tStrictHostKeyChecking no\n\n" > ~/.ssh/config
ssh-add <(echo "$2")

ssh -oStrictHostKeyChecking=no $3@$1 mkdir $FOLDER -p
scp -oStrictHostKeyChecking=no docker-compose.$4.yml $3@$1:$FOLDER/
if test "$4" = "Production"; then
  ssh -oStrictHostKeyChecking=no $3@$1 env IMAGE=$IMAGE_NAME env IMAGETAG=$5 \
    env EDO_PROD_PORT="'${EDO_PROD_PORT:-10024}'" \
    docker stack deploy -c $FOLDER/docker-compose.$4.yml $FOLDER
else
  ssh -oStrictHostKeyChecking=no $3@$1 env IMAGE=$IMAGE_NAME env IMAGETAG=$5 \
    env EDO_SECRET_KEY="'${EDO_STG_SECRET_KEY:-}'" \
    env EDO_PUBLIC_URL="'${EDO_STG_PUBLIC_URL:-}'" \
    env REESTR_USERNAME="'${EDO_STG_REESTR_USERNAME:-}'" \
    env REESTR_PASSWORD="'${EDO_STG_REESTR_PASSWORD:-}'" \
    env EDO_STG_PORT="'${EDO_STG_PORT:-10021}'" \
    docker stack deploy -c $FOLDER/docker-compose.$4.yml $FOLDER
fi
