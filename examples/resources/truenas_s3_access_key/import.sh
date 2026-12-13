#!/usr/bin/env bash
# The numeric ID of the key. TrueNAS does not return the secret again, so it
# stays empty in state.
terraform import truenas_s3_access_key.backup 4
