/* Icecast
 *
 * This program is distributed under the GNU General Public License, version 2.
 * A copy of this license is included with this source.
 *
 * Copyright 2016-2018, Philipp "ph3-der-loewe" Schafft <lion@lion.leolix.org>,
 */

#ifndef __TLS_H__
#define __TLS_H__

#include <stdbool.h>

#include "common/net/sock.h"

/* Do we have TLS Support? */
#if defined(HAVE_OPENSSL)
#define ICECAST_CAP_TLS
#endif


typedef struct tls_ctx_tag tls_ctx_t;
typedef struct tls_tag tls_t;

/* Check for a specific implementation. Returns 0 if supported, 1 if unsupported and -1 on error. */
int        tls_check_impl(const char *impl);

void       tls_initialize(void);
void       tls_shutdown(void);

tls_ctx_t *tls_ctx_new(const char *cert_file, const char *key_file, const char *cipher_list);
/* Context for outgoing connections. The certificate of the peer is always verified against the system's CAs. */
tls_ctx_t *tls_ctx_new_client(void);
void       tls_ctx_ref(tls_ctx_t *ctx);
void       tls_ctx_unref(tls_ctx_t *ctx);

tls_t     *tls_new(tls_ctx_t *ctx);
void       tls_ref(tls_t *tls);
void       tls_unref(tls_t *tls);

void       tls_set_incoming(tls_t *tls);
void       tls_set_socket(tls_t *tls, sock_t sock);

/* Run the handshake of an outgoing connection. The socket must be non-blocking.
 * hostname is used for SNI and must match the certificate. Returns 0 on success.
 */
int        tls_connect(tls_t *tls, sock_t sock, const char *hostname, int timeout_ms);
/* Number of bytes that can be read without any new data arriving at the socket. */
int        tls_pending(tls_t *tls);

int        tls_want_io(tls_t *tls);

int        tls_got_shutdown(tls_t *tls);

ssize_t    tls_read(tls_t *tls, void *buffer, size_t len);
ssize_t    tls_write(tls_t *tls, const void *buffer, size_t len);

bool       tls_error(tls_t *tls);

#endif
