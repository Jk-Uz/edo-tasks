#!/bin/bash
# Remove the Swarm stack. Args: SERVER SSH_KEY USER ENV PROJECT

PROJECT=`echo ${5//./} | tr '[:upper:]' '[:lower:]'`

PREFIX="stg"
if test "$4" = "Production"; then
  PREFIX="live"
fi

FOLDER=`echo ${PREFIX}-${PROJECT}`

mkdir -p ~/.ssh
chmod 700 ~/.ssh
eval $(ssh-agent -s)
echo -e "Host *\n\tStrictHostKeyChecking no\n\n" > ~/.ssh/config
ssh-add <(echo "$2")

ssh -oStrictHostKeyChecking=no $3@$1 docker stack rm $FOLDER
