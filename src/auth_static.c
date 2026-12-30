/* Icecast
 *
 * This program is distributed under the GNU General Public License, version 2.
 * A copy of this license is included with this source.
 *
 * Copyright 2014-2018, Philipp "ph3-der-loewe" Schafft <lion@lion.leolix.org>,
 */

/**
 * Client authentication functions
 */

#ifdef HAVE_CONFIG_H
#include <config.h>
#endif

/* for strcmp() and strdup() */
#include <stdio.h>
#include <string.h>
#include <stdlib.h>
#include <stdbool.h>
#include <time.h>
#ifndef _WIN32
#include <sys/socket.h>
#include <arpa/inet.h>
#endif

#include "common/thread/thread.h"

#include "auth.h"
#include "cfgfile.h"
#include "client.h"
#include "connection.h"
#include "util.h"
#include "util_crypt.h"

#include "logging.h"
#define CATMODULE "auth_static"

typedef struct auth_static {
    char *username;
    char *password;
    auth_alter_t action;
    char *arg;
    bool is_hashed;
} auth_static_t;

/* Slow down guessing of passwords.
 * Every network and user name together get BRAKE_BURST wrong passwords, and one
 * more every BRAKE_REFILL seconds. Correct passwords cost nothing, but are
 * refused as well while the budget is used up: otherwise guessing would go on.
 */
#define BRAKE_ENTRIES   512
#define BRAKE_BURST     10
#define BRAKE_REFILL    6 /* seconds */

typedef struct {
    char network[64];
    char username[64];
    unsigned int failures; /* 0: unused */
    time_t since; /* time up to which the refill was accounted for */
} auth_brake_t;

static auth_brake_t auth_brake[BRAKE_ENTRIES];
static mutex_t auth_brake_lock;

void auth_static_initialize(void)
{
    memset(auth_brake, 0, sizeof(auth_brake));
    thread_mutex_create(&auth_brake_lock);
}

void auth_static_shutdown(void)
{
    thread_mutex_destroy(&auth_brake_lock);
}

/* An IPv6 user normally owns a whole /64, so that counts as one.
 * Returns false for this machine: the admin panel and proxies come from there.
 */
static bool brake_network(char *out, size_t len, const char *ip)
{
    if (!ip || strncmp(ip, "127.", 4) == 0 || strncmp(ip, "::ffff:127.", 11) == 0 || strcmp(ip, "::1") == 0)
        return false;

    snprintf(out, len, "%s", ip);
#ifndef _WIN32
    {
        unsigned char addr[16];
        static const unsigned char mapped[12] = {0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff};

        if (inet_pton(AF_INET6, ip, addr) == 1 && memcmp(addr, mapped, sizeof(mapped)) != 0) {
            memset(addr + 8, 0, 8);
            inet_ntop(AF_INET6, addr, out, len);
        }
    }
#endif
    return true;
}

/* The caller holds the lock. */
static auth_brake_t *brake_find(const char *network, const char *username, time_t now)
{
    size_t i;

    for (i = 0; i < BRAKE_ENTRIES; i++) {
        auth_brake_t *e = &auth_brake[i];
        time_t refill;

        if (!e->failures || strcmp(e->network, network) != 0 || strncmp(e->username, username, sizeof(e->username) - 1) != 0)
            continue;

        if (now < e->since)
            e->since = now;
        refill = (now - e->since) / BRAKE_REFILL;
        if (refill >= (time_t)e->failures) {
            e->failures = 0;
            return NULL;
        }
        e->failures -= refill;
        e->since += refill * BRAKE_REFILL;
        return e;
    }

    return NULL;
}

static bool brake_is_on(const char *network, const char *username)
{
    auth_brake_t *e;
    bool ret;

    thread_mutex_lock(&auth_brake_lock);
    e = brake_find(network, username, time(NULL));
    ret = e && e->failures >= BRAKE_BURST;
    thread_mutex_unlock(&auth_brake_lock);

    return ret;
}

static void brake_count(const char *network, const char *username)
{
    time_t now = time(NULL);
    auth_brake_t *e;
    bool on;

    thread_mutex_lock(&auth_brake_lock);
    e = brake_find(network, username, now);
    if (!e) {
        size_t i;

        /* a free entry, or else the one that was quiet for the longest time */
        e = &auth_brake[0];
        for (i = 0; i < BRAKE_ENTRIES && e->failures; i++) {
            if (!auth_brake[i].failures || auth_brake[i].since < e->since)
                e = &auth_brake[i];
        }
        snprintf(e->network, sizeof(e->network), "%s", network);
        snprintf(e->username, sizeof(e->username), "%s", username);
        e->failures = 0;
        e->since = now;
    }
    e->failures++;
    on = e->failures == BRAKE_BURST;
    thread_mutex_unlock(&auth_brake_lock);

    if (on)
        ICECAST_LOG_WARN("Too many wrong passwords for user %#H from %s, slowing down", username, network);
}

static bool static_password_ok(const auth_static_t *auth_info, const char *password)
{
    if (auth_info->is_hashed)
        return util_crypt_check(password, auth_info->password);

    return strcmp(auth_info->password, password) == 0;
}

static auth_result static_auth(auth_client *auth_user)
{
    client_t        *client     = auth_user->client;
    auth_t          *auth       = client->auth;
    auth_static_t   *auth_info  = auth->state;
    const char      *username;
    char             network[64];
    bool             brake;

    if (auth_info->username) {
        if (!client->username)
            return AUTH_NOMATCH;
        if (strcmp(auth_info->username, client->username) != 0)
            return AUTH_NOMATCH;
    }

    if (!client->password)
        return AUTH_NOMATCH;

    username = auth_info->username ? auth_info->username : "";
    brake = brake_network(network, sizeof(network), client->con->ip);
    if (brake && brake_is_on(network, username))
        return AUTH_FAILED;

    if (!static_password_ok(auth_info, client->password)) {
        if (brake)
            brake_count(network, username);
        return AUTH_FAILED;
    }

    if (auth_info->action != AUTH_ALTER_NOOP) {
        if (auth_alter_client(auth, auth_user, auth_info->action, auth_info->arg) != 0) {
            ICECAST_LOG_ERROR("Can not alter client.");
        }
    }

    return AUTH_OK;
}

static void clear_auth (auth_t *auth)
{
    auth_static_t *auth_info = auth->state;
    if (!auth_info)
        return;

    free(auth_info->username);
    free(auth_info->password);
    free(auth_info->arg);
    free(auth_info);
    auth->state = NULL;
}

static auth_result static_userlist(auth_t *auth, xmlNodePtr srcnode)
{
    auth_static_t *auth_info = auth->state;
    xmlNodePtr    newnode;

    newnode = xmlNewChild(srcnode, NULL, XMLSTR("user"), NULL);
    xmlNewTextChild(newnode, NULL, XMLSTR("username"), XMLSTR(auth_info->username));

    return AUTH_OK;
}

int  auth_get_static_auth (auth_t *authenticator, config_options_t *options)
{
    auth_static_t *auth_info;
    int           need_user;

    if (strcmp(authenticator->type, AUTH_TYPE_STATIC) == 0) {
        need_user = 1;
    } else if (strcmp(authenticator->type, AUTH_TYPE_LEGACY_PASSWORD) == 0) {
        need_user = 0;
    } else {
        ICECAST_LOG_ERROR("Unknown type.");
        return -1;
    }

    auth_info = calloc(1, sizeof(auth_static_t));
    if (!auth_info)
        return -1;

    authenticator->authenticate_client = static_auth;
    authenticator->listuser = static_userlist;
    authenticator->free = clear_auth;
    authenticator->state = auth_info;
    authenticator->immediate = 1;

    while (options) {
        if (strcmp(options->name, "username") == 0) {
            if (auth_info->username)
                free(auth_info->username);
            auth_info->username = strdup(options->value);
        } else if (strcmp(options->name, "password") == 0) {
            if (auth_info->password)
                free(auth_info->password);
            auth_info->password = strdup(options->value);
        } else if (strcmp(options->name, "hashed") == 0) {
            auth_info->is_hashed = util_str_to_bool(options->value);
        } else if (strcmp(options->name, "action") == 0) {
            auth_info->action = auth_str2alter(options->value);
            if (auth_info->action == AUTH_ALTER_NOOP) {
                ICECAST_LOG_ERROR("Invalid action given.");
                clear_auth(authenticator);
                return -1;
            }
        } else if (strcmp(options->name, "argument") == 0) {
            util_replace_string(&(auth_info->arg), options->value);
        } else {
            ICECAST_LOG_ERROR("Unknown option: %s", options->name);
        }
        options = options->next;
    }

    if (need_user && !auth_info->username) {
        ICECAST_LOG_ERROR("Username required, but not given.");
        clear_auth(authenticator);
        return -1;
    } else if (!auth_info->password) {
        ICECAST_LOG_ERROR("Password required, but not given.");
        clear_auth(authenticator);
        return -1;
    }

    return 0;
}
