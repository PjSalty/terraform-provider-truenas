#!/usr/bin/env bash
# The numeric ID of the server, as `midclt call system.ntpserver.query` shows it.
terraform import truenas_ntp_server.internal 4
