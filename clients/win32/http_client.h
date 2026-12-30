#ifndef LANDISC_HTTP_CLIENT_H
#define LANDISC_HTTP_CLIENT_H

#include <windows.h>

typedef struct {
    int   status_code;
    char *body;
    int   body_len;
} HttpResponse;

int  http_init(void);
void http_cleanup(void);

/* Perform HTTP/1.0 GET or POST against base_url + path.
 * Caller must call http_free_response(&resp).
 * Returns 1 if an HTTP response was received, 0 on network error.
 */
int  http_request(const char *method,
                  const char *base_url,
                  const char *path,
                  const char *password,
                  const char *json_body,
                  HttpResponse *resp);

/* Larger download (up to 4 MB), used only for the optional SafeDiscShim installer. */
int http_download_installer(const char *base_url, const char *path, HttpResponse *resp);

void http_free_response(HttpResponse *resp);

/* Tiny JSON string field extractor: finds "key":"value" inside [start, end). */
int  json_get_string(const char *start, const char *end, const char *key,
                     char *out, int out_sz);

/* Tiny JSON integer field extractor: finds "key":123 inside [start, end). */
int  json_get_int(const char *start, const char *end, const char *key, int *out);

/* Escape a string for inclusion inside JSON quotes. */
void json_escape(const char *src, char *dst, int dst_sz);

/* Minimal URL query component encoder. */
void url_encode(const char *src, char *dst, int dst_sz);

#endif
