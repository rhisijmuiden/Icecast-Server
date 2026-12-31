/* -*- c-basic-offset: 4; -*- */
/* Icecast
 *
 * This program is distributed under the GNU General Public License, version 2.
 * A copy of this license is included with this source.
 *
 * Copyright 2000-2004, Jack Moffitt <jack@xiph.org,
 *                      Michael Smith <msmith@xiph.org>,
 *                      oddsock <oddsock@xiph.org>,
 *                      Karl Heyes <karl@xiph.org>
 *                      and others (see AUTHORS for details).
 * Copyright 2011-2022, Philipp "ph3-der-loewe" Schafft <lion@lion.leolix.org>,
 */

/* format_mp3.c
 **
 ** format plugin for mp3
 **
 */

#ifdef HAVE_CONFIG_H
#include <config.h>
#endif

#include <stdio.h>
#include <stdlib.h>
#include <stdbool.h>
#include <string.h>
#ifdef HAVE_STRINGS_H
# include <strings.h>
#endif

#include <igloo/sp.h>
#include <igloo/error.h>

#include "global.h"
#include "refbuf.h"
#include "event.h"
#include "source.h"
#include "client.h"
#include "connection.h"
#include "event_stream.h"

#include "stats.h"
#include "format.h"
#include "common/httpp/httpp.h"

#include "logging.h"

#include "format_mp3.h"

#define CATMODULE "format-mp3"

/* Note that this seems to be 8192 in shoutcast - perhaps we want to be the
 * same for compability with crappy clients?
 */
#define ICY_METADATA_INTERVAL 16000

static void format_mp3_free_plugin(format_plugin_t *self);
static refbuf_t *mp3_get_filter_meta (source_t *source);
static refbuf_t *mp3_get_no_meta (source_t *source);

static int  format_mp3_create_client_data (source_t *source, client_t *client);
static void free_mp3_client_data (client_t *client);
static void mp3_align_client(client_t *client);
static int format_mp3_write_buf_to_client(client_t *client);
static void write_mp3_to_file (source_t *source, refbuf_t *refbuf);
static void mp3_set_tag (format_plugin_t *plugin, const char *tag, const char *in_value, const char *charset);
static void format_mp3_apply_settings(client_t *client, format_plugin_t *format, mount_proxy *mount);


typedef struct {
    unsigned int interval;
    unsigned int since_meta_block;
    int in_metadata;
    refbuf_t *associated;       /* block sent last, only for comparing: it may be gone */
    refbuf_t *unsent;           /* own copy of the rest of a block that was sent partly */
    unsigned int unsent_offset;
} mp3_client_data;

int format_mp3_get_plugin(source_t *source)
{
    const char *metadata;
    format_plugin_t *plugin;
    mp3_state *state = calloc(1, sizeof(mp3_state));
    refbuf_t *meta;
    const char *contenttype;

    plugin = (format_plugin_t *) calloc(1, sizeof(format_plugin_t));

    plugin->type = FORMAT_TYPE_GENERIC;
    plugin->get_buffer = mp3_get_no_meta;
    plugin->write_buf_to_client = format_mp3_write_buf_to_client;
    plugin->write_buf_to_file = write_mp3_to_file;
    plugin->create_client_data = format_mp3_create_client_data;
    plugin->align_client = mp3_align_client;
    plugin->free_plugin = format_mp3_free_plugin;
    plugin->set_tag = mp3_set_tag;
    plugin->apply_settings = format_mp3_apply_settings;

    contenttype = httpp_getvar(source->parser, "content-type");
    if (contenttype == NULL) {
        /* We default to MP3 audio for old clients without content types */
        contenttype = "audio/mpeg";
    }

    if (igloo_sp_replace(contenttype, &(plugin->contenttype), igloo_instance) != igloo_ERROR_NONE) {
        ICECAST_LOG_ERROR("Cannot set content type for legacy source %#H. BAD.", source->mount);
    }

    plugin->_state = state;

    /* initial metadata needs to be blank for sending to clients and for
       comparing with new metadata */
    meta = refbuf_new (17);
    memcpy (meta->data, "\001StreamTitle='';", 17);
    state->metadata = meta;
    state->interval = -1;

    metadata = httpp_getvar (source->parser, "icy-metaint");
    if (metadata)
    {
        state->inline_metadata_interval = atoi (metadata);
        if (state->inline_metadata_interval > 0)
        {
            state->offset = 0;
            plugin->get_buffer = mp3_get_filter_meta;
            state->interval = state->inline_metadata_interval;
        }
    }

    vorbis_comment_init(&plugin->vc);
    source->format = plugin;
    thread_mutex_create(&state->url_lock);

    /* we are in global locked state here, locked by connection_complete_source(). */
    global.sources_legacy++;

    return 0;
}


static void mp3_set_tag (format_plugin_t *plugin, const char *tag, const char *in_value, const char *charset)
{
    mp3_state *source_mp3 = plugin->_state;
    char *value = NULL;

    /* protect against multiple updaters */
    thread_mutex_lock (&source_mp3->url_lock);

    if (tag==NULL)
    {
        source_mp3->update_metadata = 1;
        thread_mutex_unlock (&source_mp3->url_lock);
        return;
    }

    if (in_value) {
        if (!charset)
            charset = plugin->charset;

        value = util_conv_string (in_value, charset, "UTF-8");
        if (value == NULL)
            value = strdup(in_value);
    } else {
        thread_mutex_unlock(&source_mp3->url_lock);
        return;
    }

    if (strcmp(tag, "title") == 0 || strcmp(tag, "song") == 0) {
        tag = MP3_METADATA_TITLE;
    } else if (strcmp(tag, "artist") == 0) {
        tag = MP3_METADATA_ARTIST;
    } else if (strcmp(tag, "url") == 0) {
        tag = MP3_METADATA_URL;
    }

    format_set_vorbiscomment(plugin, tag, value);
    free (value);

    thread_mutex_unlock (&source_mp3->url_lock);
}


static void filter_shoutcast_metadata (source_t *source, char *metadata, unsigned int meta_len, bool update_vc)
{
    if (metadata)
    {
        char *end, *p;
        int len;

        do
        {
            metadata++;
            if (strncmp (metadata, "StreamTitle='", 13))
                break;
            if ((end = strstr (metadata+13, "\';")) == NULL)
                break;
            len = (end - metadata) - 13;
            p = calloc (1, len+1);
            if (p)
            {
                const char *charset = source->format->charset;

                memcpy (p, metadata+13, len);
                /* Sources and relays send UTF-8 as well, without saying so. */
                if (update_vc && xmlCheckUTF8((const xmlChar *)p))
                    charset = NULL;
                logging_playlist (source->mount, p, source->listeners);
                event_emit_va("format-metadata-changed", EVENT_EXTRA_SOURCE, source, EVENT_EXTRA_LIST_END);
                stats_event_conv (source->mount, "title", p, charset);
                stats_event_conv (source->mount, "display-title", p, charset);
                if (update_vc) {
                    char *utf8 = charset ? util_conv_string (p, charset, "UTF-8") : NULL;
                    format_set_vorbiscomment(source->format, MP3_METADATA_TITLE, utf8 ? utf8 : p);
                    free (utf8);
                }
                yp_touch (source->mount);
                free (p);
                playlist_push_track(source->history, &source->format->vc);
                event_stream_emit_vc(source, &source->format->vc);
            }
        } while (0);
    }
}


static void format_mp3_apply_settings (client_t *client, format_plugin_t *format, mount_proxy *mount)
{
    mp3_state *source_mp3 = format->_state;

    source_mp3->interval = -1;
    free (format->charset);
    format->charset = NULL;

    if (mount)
    {
        if (mount->mp3_meta_interval >= 0)
            source_mp3->interval = mount->mp3_meta_interval;
        if (mount->charset)
            format->charset = strdup (mount->charset);
    }
    if (source_mp3->interval < 0)
    {
        const char *metadata = httpp_getvar (client->parser, "icy-metaint");
        source_mp3->interval = ICY_METADATA_INTERVAL;
        if (metadata)
        {
            int interval = atoi (metadata);
            if (interval > 0)
                source_mp3->interval = interval;
        }
    }

    if (format->charset == NULL) {
        ICECAST_LOG_INFO("No charset given for mount %#H with source client %zu, assuming ISO8859-1", mount ? mount->mountname : NULL, client->con->id);
        format->charset = strdup("ISO8859-1");
    }

    ICECAST_LOG_DEBUG("sending metadata interval %d", source_mp3->interval);
    ICECAST_LOG_DEBUG("charset %s", format->charset);
}


/* called from the source thread when the metadata has been updated.
 * The artist title are checked and made ready for clients to send
 */
static void mp3_set_title(source_t *source)
{
    const char streamtitle[] = "StreamTitle='";
    const char streamurl[] = "StreamUrl='";
    const char *in_url_artist, *in_url_title, *in_url;
    char *url_artist = NULL;
    char *url_title = NULL;
    char *url = NULL;
    size_t size;
    unsigned char len_byte;
    refbuf_t *p;
    unsigned int len = sizeof(streamtitle) + 2; /* the StreamTitle, quotes, ; and null */
    mp3_state *source_mp3 = source->format->_state;
    const char *charset = source->format->charset;

    /* make sure the url data does not disappear from under us */
    thread_mutex_lock (&source_mp3->url_lock);
    in_url_artist = vorbis_comment_query(&source->format->vc, MP3_METADATA_ARTIST, 0);
    in_url_title = vorbis_comment_query(&source->format->vc, MP3_METADATA_TITLE, 0);
    in_url = vorbis_comment_query(&source->format->vc, MP3_METADATA_URL, 0);

    /* work out message length */
    if (in_url_artist) {
        url_artist = util_conv_string(in_url_artist, "UTF-8", charset);
        if (url_artist)
            len += strlen(url_artist);
    }

    if (in_url_title) {
        url_title = util_conv_string(in_url_title, "UTF-8", charset);
        ICECAST_LOG_DDEBUG("Converted % #H (UTF-8) to % #H (%s)", in_url_title, url_title, charset);
        if (url_title)
            len += strlen(url_title);
    }

    if (url_artist && url_title)
        len += 3;

    if (source_mp3->inline_url) {
        char *end = strstr (source_mp3->inline_url + 11, "';");
        if (end)
            len += end - source_mp3->inline_url+2;
    } else if (in_url) {
        url = util_conv_string(in_url, "UTF-8", charset);
        if (url)
            len += strlen(url) + strlen(streamurl) + 2;
    }

#define MAX_META_LEN 255*16
    if (len > MAX_META_LEN)
    {
        thread_mutex_unlock (&source_mp3->url_lock);
        ICECAST_LOG_WARN("Metadata too long at %d chars", len);
        free(url_artist);
        free(url_title);
        free(url);
        return;
    }
    /* work out the metadata len byte */
    len_byte = (len-1) / 16 + 1;

    /* now we know how much space to allocate, +1 for the len byte */
    size = len_byte * 16 + 1;

    p = refbuf_new (size);
    if (p)
    {
        mp3_state *source_mp3 = source->format->_state;
        int r;

        memset (p->data, '\0', size);
        if (url_artist && url_title) {
            r = snprintf (p->data, size, "%c%s%s - %s';", len_byte, streamtitle,
                    url_artist, url_title);
        } else if (url_title) {
            r = snprintf (p->data, size, "%c%s%s';", len_byte, streamtitle,
                    url_title);
        } else {
            r = snprintf (p->data, size, "%c%s';", len_byte, streamtitle);
        }

        if (r > 0)
        {
            if (source_mp3->inline_url)
            {
                const char *value = source_mp3->inline_url + 11; /* skip "StreamUrl='" */
                const char *end = strstr (value, "';");
                if (end && (ssize_t)(size-r) > (end - source_mp3->inline_url + 2))
                    snprintf (p->data+r, size-r, "StreamUrl='%.*s';", (int)(end - value), value);
            }
            else if (url)
                snprintf (p->data+r, size-r, "StreamUrl='%s';", url);
        }
        ICECAST_LOG_DEBUG("shoutcast metadata block setup with %s", p->data+1);
        filter_shoutcast_metadata (source, p->data, size, false);

        /* inline_url points into the buffer we are about to release, so it must
         * be moved over to the new one (CVE-2026-132177). */
        if (source_mp3->inline_url)
            source_mp3->inline_url = strstr (p->data+1, "StreamUrl='");
        refbuf_release (source_mp3->metadata);
        source_mp3->metadata = p;
    }
    thread_mutex_unlock (&source_mp3->url_lock);

    free(url_artist);
    free(url_title);
    free(url);
}


/* send the appropriate metadata, and return the number of bytes written
 * which is 0 or greater.  Check the client in_metadata value afterwards
 * to see if all metadata has been sent
 */
static int send_stream_metadata (client_t *client, refbuf_t *associated)
{
    static const char no_title[] = "\001StreamTitle='';";
    int ret;
    const char *metadata;
    unsigned int meta_len;
    mp3_client_data *client_mp3 = client->format_data;

    if (client_mp3->unsent)
    {
        /* Finish the block that was started. By now the client may be at a
         * buffer with another title, or at another source. */
        metadata = client_mp3->unsent->data + client_mp3->unsent_offset;
        meta_len = client_mp3->unsent->len - client_mp3->unsent_offset;
    }
    else
    {
        /* If there is a change in metadata then send it else
         * send a single zero value byte in its place
         */
        if (associated && associated != client_mp3->associated)
        {
            metadata = associated->data;
            meta_len = associated->len;
        }
        else if (associated)
        {
            metadata = "\0";
            meta_len = 1;
        }
        else
        {
            metadata = no_title;
            meta_len = sizeof(no_title);
        }
        client_mp3->associated = associated;
    }
    ret = client_send_bytes(client, metadata, meta_len);
    if (ret < 0)
        ret = 0;

    if ((unsigned int)ret == meta_len)
    {
        refbuf_release(client_mp3->unsent);
        client_mp3->unsent = NULL;
        client_mp3->unsent_offset = 0;
        client_mp3->in_metadata = 0;
        client_mp3->since_meta_block = 0;
        return ret;
    }
    if (!client_mp3->unsent)
    {
        client_mp3->unsent = refbuf_new(meta_len);
        memcpy(client_mp3->unsent->data, metadata, meta_len);
    }
    client_mp3->unsent_offset += ret;
    client_mp3->in_metadata = 1;

    return ret;
}


/* Handler for writing mp3 data to a client, taking into account whether
 * client has requested shoutcast style metadata updates
 */
static int format_mp3_write_buf_to_client(client_t *client)
{
    int ret, written = 0;
    mp3_client_data *client_mp3 = client->format_data;
    refbuf_t *refbuf = client->refbuf;
    char *buf = refbuf->data + client->pos;
    unsigned int len = refbuf->len - client->pos;

    do
    {
        /* send any unwritten metadata to the client */
        if (client_mp3->in_metadata)
        {
            refbuf_t *associated = refbuf->associated;
            ret = send_stream_metadata(client, associated);

            if (client_mp3->in_metadata)
                break;
            written += ret;
        }
        /* see if we need to send the current metadata to the client */
        if (client_mp3->interval)
        {
            unsigned int remaining = client_mp3->interval -
                client_mp3->since_meta_block;

            /* leading up to sending the metadata block */
            if (remaining <= len)
            {
                /* send any mp3 before the metadata block */
                if (remaining)
                {
                    ret = client_send_bytes (client, buf, remaining);

                    if (ret > 0)
                    {
                        client_mp3->since_meta_block += ret;
                        client->pos += ret;
                    }
                    if (ret < (int)remaining)
                        break;
                    written += ret;
                }
                ret = send_stream_metadata (client, refbuf->associated);
                if (client_mp3->in_metadata)
                    break;
                written += ret;
                buf += remaining;
                len -= remaining;
                /* limit how much mp3 we send if using small intervals */
                if (len > client_mp3->interval)
                    len = client_mp3->interval;
            }
        }
        /* write any mp3, maybe after the metadata block */
        if (len)
        {
            ret = client_send_bytes (client, buf, len);

            if (ret > 0)
            {
                client_mp3->since_meta_block += ret;
                client->pos += ret;
            }
            if (ret < (int)len)
                break;
            written += ret;
        }
        ret = 0;
    } while (0);

    if (ret > 0)
        written += ret;
    return written;
}

static void format_mp3_free_plugin(format_plugin_t *self)
{
    /* free the plugin instance */
    mp3_state *state = self->_state;

    thread_mutex_destroy(&state->url_lock);
    free(self->charset);
    refbuf_release(state->metadata);
    refbuf_release(state->read_data);
    free(state);
    vorbis_comment_clear(&self->vc);
    free(self);

    global_lock();
    global.sources_legacy--;
    global_unlock();
}


/* This does the actual reading, making sure the read data is packaged in
 * blocks of 1400 bytes (near the common MTU size). This is because many
 * incoming streams come in small packets which could waste a lot of
 * bandwidth with many listeners due to headers and such like.
 */
static int complete_read(source_t *source)
{
    ssize_t bytes;
    format_plugin_t *format = source->format;
    mp3_state *source_mp3 = format->_state;
    char *buf;
    refbuf_t *refbuf;

#define REFBUF_SIZE 1400

    if (source_mp3->read_data == NULL)
    {
        source_mp3->read_data = refbuf_new (REFBUF_SIZE);
        source_mp3->read_count = 0;
    }
    buf = source_mp3->read_data->data + source_mp3->read_count;

    bytes = client_body_read(source->client, buf, REFBUF_SIZE-source_mp3->read_count);
    if (bytes < 0)
    {
        /* Why do we do this here (not source.c)? -- ph3-der-loewe, 2018-04-17 */
        if (client_body_eof(source->client))
        {
            refbuf_release (source_mp3->read_data);
            source_mp3->read_data = NULL;
        }
        return 0;
    }
    source_mp3->read_count += bytes;
    refbuf = source_mp3->read_data;
    refbuf->len = source_mp3->read_count;
    format->read_bytes += bytes;

    if (source_mp3->read_count < REFBUF_SIZE)
    {
        if (source_mp3->read_count == 0)
        {
            refbuf_release (source_mp3->read_data);
            source_mp3->read_data = NULL;
        }
        return 0;
    }
    return 1;
}


/* read an mp3 stream which does not have shoutcast style metadata */
static refbuf_t *mp3_get_no_meta (source_t *source)
{
    refbuf_t *refbuf;
    mp3_state *source_mp3 = source->format->_state;

    if (complete_read (source) == 0)
        return NULL;

    refbuf = source_mp3->read_data;
    source_mp3->read_data = NULL;

    if (source_mp3->update_metadata)
    {
        mp3_set_title (source);
        source_mp3->update_metadata = 0;
    }
    refbuf->associated = source_mp3->metadata;
    refbuf_addref (source_mp3->metadata);
    refbuf->sync_point = 1;
    return refbuf;
}


/* read mp3 data with inlined metadata from the source. Filter out the
 * metadata so that the mp3 data itself is store on the queue and the
 * metadata is is associated with it
 */
static refbuf_t *mp3_get_filter_meta(source_t *source)
{
    refbuf_t *refbuf;
    format_plugin_t *plugin = source->format;
    mp3_state *source_mp3 = plugin->_state;
    unsigned char *src;
    unsigned int bytes, mp3_block;

    if (complete_read (source) == 0)
        return NULL;

    refbuf = source_mp3->read_data;
    source_mp3->read_data = NULL;
    src = (unsigned char *)refbuf->data;

    if (source_mp3->update_metadata)
    {
        mp3_set_title (source);
        source_mp3->update_metadata = 0;
    }
    /* fill the buffer with the read data */
    bytes = source_mp3->read_count;
    refbuf->len = 0;
    while (bytes > 0)
    {
        unsigned int metadata_remaining;

        mp3_block = source_mp3->inline_metadata_interval - source_mp3->offset;

        /* is there only enough to account for mp3 data */
        if (bytes <= mp3_block)
        {
            refbuf->len += bytes;
            source_mp3->offset += bytes;
            break;
        }
        /* we have enough data to get to the metadata
         * block, but only transfer upto it */
        if (mp3_block)
        {
            src += mp3_block;
            bytes -= mp3_block;
            refbuf->len += mp3_block;
            source_mp3->offset += mp3_block;
            continue;
        }

        /* process the inline metadata, len == 0 indicates not seen any yet */
        if (source_mp3->build_metadata_len == 0)
        {
            memset (source_mp3->build_metadata, 0,
                    sizeof (source_mp3->build_metadata));
            source_mp3->build_metadata_offset = 0;
            source_mp3->build_metadata_len = 1 + (*src * 16);
        }

        /* do we have all of the metatdata block */
        metadata_remaining = source_mp3->build_metadata_len -
            source_mp3->build_metadata_offset;
        if (bytes < metadata_remaining)
        {
            memcpy (source_mp3->build_metadata +
                    source_mp3->build_metadata_offset, src, bytes);
            source_mp3->build_metadata_offset += bytes;
            break;
        }
        /* copy all bytes except the last one, that way we
         * know a null byte terminates the message */
        memcpy (source_mp3->build_metadata + source_mp3->build_metadata_offset,
                src, metadata_remaining-1);

        /* overwrite metadata in the buffer */
        bytes -= metadata_remaining;
        memmove (src, src+metadata_remaining, bytes);

        /* assign metadata if it's greater than 1 byte, and the text has changed */
        if (source_mp3->build_metadata_len > 1 &&
                strcmp (source_mp3->build_metadata+1, source_mp3->metadata->data+1) != 0)
        {
            refbuf_t *meta = refbuf_new (source_mp3->build_metadata_len);
            memcpy (meta->data, source_mp3->build_metadata,
                    source_mp3->build_metadata_len);

            ICECAST_LOG_DEBUG("shoutcast metadata %.*s", 4080, meta->data+1);
            if (strncmp (meta->data+1, "StreamTitle=", 12) == 0)
            {
                /* mp3_set_tag() may change the tags at the same time */
                thread_mutex_lock (&source_mp3->url_lock);
                filter_shoutcast_metadata (source, source_mp3->build_metadata,
                        source_mp3->build_metadata_len, true);
                thread_mutex_unlock (&source_mp3->url_lock);
                refbuf_release (source_mp3->metadata);
                source_mp3->metadata = meta;
                source_mp3->inline_url = strstr (meta->data+1, "StreamUrl='");
            }
            else
            {
                ICECAST_LOG_ERROR("Incorrect metadata format, ending stream");
                source->running = 0;
                refbuf_release (refbuf);
                refbuf_release (meta);
                return NULL;
            }
        }
        source_mp3->offset = 0;
        source_mp3->build_metadata_len = 0;
    }
    /* the data we have just read may of just been metadata */
    if (refbuf->len == 0)
    {
        refbuf_release (refbuf);
        return NULL;
    }
    refbuf->associated = source_mp3->metadata;
    refbuf_addref (source_mp3->metadata);
    refbuf->sync_point = 1;

    return refbuf;
}


static int format_mp3_create_client_data(source_t *source, client_t *client)
{
    mp3_client_data *client_mp3 = calloc(1, sizeof(mp3_client_data));
    mp3_state *source_mp3 = source->format->_state;
    const char *metadata;
    /* the +-2 is for overwriting the last set of \r\n */
    unsigned remaining = 4096 - client->refbuf->len + 2;
    char *ptr = client->refbuf->data + client->refbuf->len - 2;
    int bytes;
    const char *useragent;

    if (client_mp3 == NULL)
        return -1;

    /* hack for flash player, it wants a length.  It has also been reported that the useragent
     * appears as MSIE if run in internet explorer */
    useragent = httpp_getvar (client->parser, "user-agent");
    if (httpp_getvar(client->parser, "x-flash-version") ||
            (useragent && strstr(useragent, "MSIE")))
    {
        bytes = snprintf (ptr, remaining, "Content-Length: 221183499\r\n");
        remaining -= bytes;
        ptr += bytes;
    }

    client->format_data = client_mp3;
    client->free_client_data = free_mp3_client_data;
    metadata = httpp_getvar(client->parser, "icy-metadata");
    if (metadata && atoi(metadata))
    {
        if (source_mp3->interval >= 0)
            client_mp3->interval = source_mp3->interval;
        else
            client_mp3->interval = ICY_METADATA_INTERVAL;
        if (client_mp3->interval)
        {
            bytes = snprintf (ptr, remaining, "icy-metaint:%u\r\n",
                    client_mp3->interval);
            if (bytes > 0)
            {
                remaining -= bytes;
                ptr += bytes;
            }
        }
    }
    bytes = snprintf (ptr, remaining, "\r\n");
    remaining -= bytes;
    ptr += bytes;

    client->refbuf->len = 4096 - remaining;

    return 0;
}


#define FRAME_HEADER_SIZE 6
#define FRAME_MAX_SIZE 8191
/* room for a start anywhere in the longest frame, and the two frames and the header after it */
#define ALIGN_WINDOW (3 * FRAME_MAX_SIZE + FRAME_HEADER_SIZE)
/* a source can make very small buffers, so limit how many of them a new client may cost */
#define ALIGN_MAX_BUFFERS 256

/* Length in bytes of the MPEG audio (layer I, II, III) or ADTS AAC frame with this header, 0 if it is no header.
 * key gets the parts that stay the same from frame to frame.
 */
static size_t frame_length(const unsigned char h[FRAME_HEADER_SIZE], unsigned int *key)
{
    static const unsigned short bitrates[5][16] = { /* kbit/s */
        {0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0}, /* MPEG 1 layer I */
        {0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0},    /* MPEG 1 layer II */
        {0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0},     /* MPEG 1 layer III */
        {0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0},    /* MPEG 2 layer I */
        {0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}          /* MPEG 2 layer II and III */
    };
    static const unsigned short samplerates[3] = {44100, 48000, 32000};
    unsigned int version, layer, bitrate, samplerate, padding;

    if (h[0] != 0xFF || (h[1] & 0xE0) != 0xE0)
        return 0;

    layer = 4 - ((h[1] >> 1) & 3);
    if (layer == 4) /* ADTS */
    {
        size_t length = ((h[3] & 0x03) << 11) | (h[4] << 3) | (h[5] >> 5);

        if ((h[1] & 0xF0) != 0xF0 || ((h[2] >> 2) & 0x0F) > 12 || length < 7)
            return 0;
        *key = (h[1] << 8) | (h[2] & 0xFC);
        return length;
    }

    version = (h[1] >> 3) & 3; /* 3: MPEG 1, 2: MPEG 2, 0: MPEG 2.5 */
    if (version == 1 || ((h[2] >> 2) & 3) == 3)
        return 0;
    samplerate = samplerates[(h[2] >> 2) & 3] >> (version == 3 ? 0 : version == 2 ? 1 : 2);
    bitrate = bitrates[version == 3 ? layer - 1 : layer == 1 ? 3 : 4][h[2] >> 4] * 1000;
    if (bitrate == 0)
        return 0;
    padding = (h[2] >> 1) & 1;
    *key = (h[1] << 8) | (h[2] & 0x0C);

    if (layer == 1)
        return (12 * bitrate / samplerate + padding) * 4;
    return (layer == 3 && version != 3 ? 72 : 144) * bitrate / samplerate + padding;
}

/* Let a new client start on the first byte of a frame. Browsers recognise such a stream at once. When it starts
 * halfway through a frame they first collect 128 KiB, which takes seconds and much longer if the source is slow.
 * Without three frames in a row the client stays where it is.
 */
static void mp3_align_client(client_t *client)
{
    refbuf_t *refbuf;
    unsigned char *window = malloc(ALIGN_WINDOW);
    size_t filled = 0, start;
    int buffers = 0;

    if (window == NULL)
        return;

    for (refbuf = client->refbuf; refbuf && filled < ALIGN_WINDOW && buffers < ALIGN_MAX_BUFFERS; refbuf = refbuf->next)
    {
        size_t len = refbuf->len;

        if (len > ALIGN_WINDOW - filled)
            len = ALIGN_WINDOW - filled;
        memcpy(window + filled, refbuf->data, len);
        filled += len;
        buffers++;
    }

    for (start = 0; start < FRAME_MAX_SIZE && start < filled; start++)
    {
        unsigned int key = 0, first_key = 0;
        size_t offset = start;
        int frames;

        for (frames = 0; frames < 3 && offset + FRAME_HEADER_SIZE <= filled; frames++)
        {
            size_t length = frame_length(window + offset, &key);

            if (length == 0 || (frames && key != first_key))
                break;
            first_key = key;
            offset += length;
        }
        if (frames < 3)
            continue;

        refbuf = client->refbuf;
        while (start >= refbuf->len)
        {
            start -= refbuf->len;
            refbuf = refbuf->next;
        }
        if (refbuf != client->refbuf)
            client_set_queue(client, refbuf);
        client->pos = start;
        break;
    }
    free(window);
}


static void free_mp3_client_data (client_t *client)
{
    mp3_client_data *client_mp3 = client->format_data;

    if (client_mp3)
        refbuf_release (client_mp3->unsent);
    free (client_mp3);
    client->format_data = NULL;
}


static void write_mp3_to_file (source_t *source, refbuf_t *refbuf)
{
    source_write_dumpfile(source, refbuf->data, refbuf->len);
}

