/*
 * http_client.h - Minimal HTTP/1.0 client & JSON helpers for LanDisc Classic
 * MIT License - CraZyP Productions
 */

#ifndef LANDISC_HTTP_CLIENT_H
#define LANDISC_HTTP_CLIENT_H

#include "net_transport.h"

typedef struct {
    char           host[128];
    unsigned short port;
    char           user[64];
    char           pass[64];
    NetMode        mode;
} ServerPrefs;

/* Load/save preferences in System Folder:Preferences:LanDisc Prefs. */
void prefs_default(ServerPrefs *p);
void prefs_load(ServerPrefs *p);
OSErr prefs_save(const ServerPrefs *p);

/* Perform an HTTP/1.0 GET or POST request. Body is written into resp_buf (NUL-terminated). */
Boolean http_request(const ServerPrefs *prefs,
                     const char *method,
                     const char *path,
                     const char *content_type,
                     const char *body,
                     long body_len,
                     int *out_status,
                     char *resp_buf,
                     long resp_max,
                     long *out_len,
                     char *errbuf,
                     short errsz);

/* Stream an HTTP/1.0 GET response directly into a Classic Mac file. */
Boolean http_download_to_file(const ServerPrefs *prefs,
                              const char *path,
                              short vref,
                              long dirID,
                              ConstStr255Param filename,
                              int *out_status,
                              long *out_bytes,
                              char *errbuf,
                              short errsz);

/* URL-encode a filename segment (spaces -> %20, etc.). */
void http_url_encode(const char *src, char *dst, short dstsz);

/* Escape a C string for JSON string literal output (without surrounding quotes). */
void json_escape(const char *src, char *dst, short dstsz);

/* Find the next JSON object {...} inside [p, end). Returns pointer after '}' or NULL. */
const char *json_next_object(const char *p, const char *end,
                             const char **obj_start, const char **obj_end);

/* Extract a JSON string field from object [obj_start, obj_end). Returns true if found. */
Boolean json_get_string(const char *obj_start, const char *obj_end,
                        const char *key, char *out, short outsz);

/* Extract a JSON integer field from object [obj_start, obj_end). Returns true if found. */
Boolean json_get_int(const char *obj_start, const char *obj_end,
                     const char *key, long *out_val);

#endif /* LANDISC_HTTP_CLIENT_H */
