/* Icecast
 *
 * This program is distributed under the GNU General Public License, version 2.
 * A copy of this license is included with this source.
 *
 * Copyright 2015,      Philipp "ph3-der-loewe" Schafft <lion@lion.leolix.org>,
 */

#ifdef HAVE_CONFIG_H
#include <config.h>
#endif

#include <libxml/xmlmemory.h>
#include <libxml/parser.h>
#include <libxml/tree.h>

/* for free() and strdup() */
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include <stdbool.h>
#include <ctype.h>
#include <time.h>

#include "common/thread/thread.h"

#include "playlist.h"

/* for XMLSTR() */
#include "cfgfile.h"

/* for util_conv_string() */
#include "util.h"

#include "logging.h"
#define CATMODULE "playlist"

typedef struct playlist_track_tag playlist_track_t;

struct playlist_tag {
    size_t refc;
    ssize_t max_tracks;
    playlist_track_t *first;
    /* copy of all tags of the current track, as KEY=value */
    char **tags;
    size_t tags_len;
    /* the source thread adds tracks while others render the list */
    mutex_t lock;
};

struct playlist_track_tag {
    char *title;
    char *creator;
    char *album;
    char *trackNum;
    time_t started;
    playlist_track_t *next;
};

static void __free_track(playlist_track_t *track)
{
    if (track->title)
        free(track->title);
    if (track->creator)
        free(track->creator);
    if (track->album)
        free(track->album);
    if (track->trackNum)
        free(track->trackNum);
    free(track);
}

static void __free_tags(char **tags, size_t len)
{
    size_t i;

    for (i = 0; i < len; i++)
        free(tags[i]);
    free(tags);
}

/* Invalid UTF-8 would make the whole statistics document unreadable. */
static char * __utf8(const char *value)
{
    if (!xmlCheckUTF8(XMLSTR(value)))
        return util_conv_string(value, "ISO8859-1", "UTF-8");
    return strdup(value);
}

static char * __query_vc(vorbis_comment *vc, const char *key)
{
    char *value = vorbis_comment_query(vc, key, 0);
    if (!value)
        return NULL;
    return __utf8(value);
}

static bool __same(const char *a, const char *b)
{
    return a && b ? strcmp(a, b) == 0 : a == b;
}

static bool __same_track(const playlist_track_t *a, const playlist_track_t *b)
{
    return __same(a->title, b->title) && __same(a->creator, b->creator) &&
        __same(a->album, b->album) && __same(a->trackNum, b->trackNum);
}

playlist_t * playlist_new(ssize_t max_tracks)
{
    playlist_t *playlist = calloc(1, sizeof(playlist_t));

    if (!playlist)
       return NULL;

    playlist->refc = 1;
    playlist->max_tracks = max_tracks;
    thread_mutex_create(&playlist->lock);

    return playlist;
}

int          playlist_ref(playlist_t *playlist)
{
    if (!playlist)
        return -1;
    playlist->refc++;
    return 0;
}

int          playlist_release(playlist_t *playlist)
{
    playlist_track_t *track;

    if (!playlist)
        return -1;
    playlist->refc--;
    if (playlist->refc)
        return 0;

    while ((track = playlist->first)) {
        playlist->first = track->next;
        __free_track(track);
    }

    __free_tags(playlist->tags, playlist->tags_len);
    thread_mutex_destroy(&playlist->lock);
    free(playlist);
    return 0;
}

int          playlist_set_max_tracks(playlist_t *playlist, ssize_t max_tracks)
{
    if (!playlist)
        return -1;
    playlist->max_tracks = max_tracks;
    return 0;
}


int          playlist_push_track(playlist_t *playlist, vorbis_comment *vc)
{
    playlist_track_t *track, *last = NULL, **cur;
    ssize_t num = 0;
    char **tags = NULL;
    size_t tags_len = 0;

    if (!playlist)
        return -1;

    track = calloc(1, sizeof(playlist_track_t));
    if (!track)
        return -1;

    track->started = time(NULL);
    if (vc) {
        track->title = __query_vc(vc, "TITLE");
        track->creator = __query_vc(vc, "ARTIST");
        track->album = __query_vc(vc, "ALBUM");
        track->trackNum = __query_vc(vc, "TRACKNUMBER");

        if (!track->title && !track->creator && !track->album && !track->trackNum) {
            /* no useful meta data has been found. try ICY style meta data */
            track->title = __query_vc(vc, "X_ICY_TITLE");
        }

        if (vc->comments > 0)
            tags = calloc(vc->comments, sizeof(*tags));
        if (tags) {
            int i;

            for (i = 0; i < vc->comments; i++) {
                tags[tags_len] = __utf8(vc->user_comments[i]);
                if (tags[tags_len])
                    tags_len++;
            }
        }
    }

    thread_mutex_lock(&playlist->lock);
    __free_tags(playlist->tags, playlist->tags_len);
    playlist->tags = tags;
    playlist->tags_len = tags_len;

    cur = &playlist->first;
    while (*cur) {
        last = *cur;
        cur = &last->next;
        num++;
    }

    /* encoders repeat the title of the track that is already playing */
    if (last && __same_track(last, track)) {
        thread_mutex_unlock(&playlist->lock);
        __free_track(track);
        return 0;
    }
    *cur = track;

    num++; /* the extra track we just inserted */

    while (playlist->max_tracks > 0 && num > playlist->max_tracks) {
        playlist_track_t *to_free = playlist->first;
        playlist->first = to_free->next;
        __free_track(to_free);
        num--;
    }
    thread_mutex_unlock(&playlist->lock);

    return 0;
}

xmlNodePtr   playlist_render_xspf(playlist_t *playlist)
{
    xmlNodePtr rootnode, tracklist, tracknode;
    playlist_track_t *track;

    if (!playlist)
        return NULL;

    rootnode = xmlNewNode(NULL, XMLSTR("playlist"));
    xmlSetProp(rootnode, XMLSTR("version"), XMLSTR("1"));
    xmlSetProp(rootnode, XMLSTR("xmlns"), XMLSTR(XMLNS_XSPF));

    tracklist = xmlNewNode(NULL, XMLSTR("trackList"));
    xmlAddChild(rootnode, tracklist);

    thread_mutex_lock(&playlist->lock);
    track = playlist->first;
    while (track) {
        char started[32];

        tracknode = xmlNewNode(NULL, XMLSTR("track"));
        xmlAddChild(tracklist, tracknode);
        /* TODO: Handle meta data */
        if (track->title)
            xmlNewTextChild(tracknode, NULL, XMLSTR("title"), XMLSTR(track->title));
        if (track->creator)
            xmlNewTextChild(tracknode, NULL, XMLSTR("creator"), XMLSTR(track->creator));
        if (track->album)
            xmlNewTextChild(tracknode, NULL, XMLSTR("album"), XMLSTR(track->album));
        if (track->trackNum)
            xmlNewTextChild(tracknode, NULL, XMLSTR("trackNum"), XMLSTR(track->trackNum));
        /* not part of XSPF: when this track started, in unix seconds */
        snprintf(started, sizeof(started), "%lld", (long long int)track->started);
        xmlNewTextChild(tracknode, NULL, XMLSTR("started"), XMLSTR(started));
        track = track->next;
    }
    thread_mutex_unlock(&playlist->lock);

    return rootnode;
}

void         playlist_render_tags(playlist_t *playlist, xmlNodePtr node)
{
    size_t i;

    if (!playlist)
        return;

    thread_mutex_lock(&playlist->lock);
    for (i = 0; i < playlist->tags_len; i++) {
        const char *tag = playlist->tags[i];
        const char *value = strchr(tag, '=');
        char *name, *p;

        if (!value)
            continue;
        name = strndup(tag, value - tag);
        if (!name)
            continue;
        for (p = name; *p; p++)
            *p = tolower((unsigned char)*p);
        /* sources choose these names; not all of them can be an element */
        if (xmlValidateNCName(XMLSTR(name), 0) == 0)
            xmlNewTextChild(node, NULL, XMLSTR(name), XMLSTR(value + 1));
        free(name);
    }
    thread_mutex_unlock(&playlist->lock);
}
