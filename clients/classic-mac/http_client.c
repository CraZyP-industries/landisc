/*
 * http_client.c - HTTP/1.0 client, Preferences I/O, and lightweight JSON parser
 * MIT License - CraZyP Productions
 */

#include "http_client.h"

#include <Files.h>
#include <Folders.h>
#include <string.h>
#include <stdio.h>
#include <stdlib.h>

static const unsigned char kPrefsFilename[] = "\015LanDisc Prefs";
#define PREFS_FILENAME kPrefsFilename

void prefs_default(ServerPrefs *p) {
    memset(p, 0, sizeof(*p));
    p->port = 8080;
    p->mode = kNetModeAuto;
}

static Boolean get_prefs_folder(short *vref, long *dirID, Boolean create) {
    if (FindFolder(kOnSystemDisk, kPreferencesFolderType,
                   create ? kCreateFolder : kDontCreateFolder, vref, dirID) == noErr) {
        return true;
    }
    *vref = 0;
    *dirID = 0;
    return false;
}

static void trim_crlf(char *s) {
    size_t n = strlen(s);
    while (n > 0 && (s[n - 1] == '\r' || s[n - 1] == '\n' || s[n - 1] == ' ' || s[n - 1] == '\t')) {
        s[--n] = '\0';
    }
}

void prefs_load(ServerPrefs *p) {
    short vref = 0, refNum = 0;
    long dirID = 0, count = 0;
    char buf[1024];
    char *line, *next;

    prefs_default(p);
    get_prefs_folder(&vref, &dirID, false);
    if (HOpen(vref, dirID, PREFS_FILENAME, fsRdPerm, &refNum) != noErr) return;

    count = (long)sizeof(buf) - 1;
    FSRead(refNum, &count, buf);
    FSClose(refNum);
    if (count < 0) count = 0;
    buf[count] = '\0';

    line = buf;
    while (*line) {
        char *eq;
        next = line;
        while (*next && *next != '\r' && *next != '\n') next++;
        if (*next) {
            *next++ = '\0';
            while (*next == '\r' || *next == '\n') next++;
        }
        trim_crlf(line);
        eq = strchr(line, '=');
        if (eq) {
            *eq++ = '\0';
            if (strcmp(line, "host") == 0) {
                strncpy(p->host, eq, sizeof(p->host) - 1);
                p->host[sizeof(p->host) - 1] = '\0';
            } else if (strcmp(line, "port") == 0) {
                long v = atol(eq);
                if (v > 0 && v <= 65535L) p->port = (unsigned short)v;
            } else if (strcmp(line, "user") == 0) {
                strncpy(p->user, eq, sizeof(p->user) - 1);
                p->user[sizeof(p->user) - 1] = '\0';
            } else if (strcmp(line, "pass") == 0) {
                strncpy(p->pass, eq, sizeof(p->pass) - 1);
                p->pass[sizeof(p->pass) - 1] = '\0';
            } else if (strcmp(line, "mode") == 0) {
                p->mode = (strcmp(eq, "share") == 0) ? kNetModeShareOnly : kNetModeAuto;
            }
        }
        line = next;
    }
}

OSErr prefs_save(const ServerPrefs *p) {
    short vref = 0, refNum = 0;
    long dirID = 0, count;
    OSErr err;
    char buf[512];

    get_prefs_folder(&vref, &dirID, true);
    err = HCreate(vref, dirID, PREFS_FILENAME, 'LnDs', 'TEXT');
    if (err != noErr && err != dupFNErr) return err;

    err = HOpen(vref, dirID, PREFS_FILENAME, fsWrPerm, &refNum);
    if (err != noErr) return err;

    SetEOF(refNum, 0);
    count = (long)snprintf(buf, sizeof(buf),
                           "host=%s\rport=%u\ruser=%s\rpass=%s\rmode=%s\r",
                           p->host, (unsigned)(p->port ? p->port : 8080),
                           p->user, p->pass,
                           (p->mode == kNetModeShareOnly) ? "share" : "auto");
    err = FSWrite(refNum, &count, buf);
    FSClose(refNum);
    return err;
}

static void base64_encode(const char *in, char *out, short outsz) {
    static const char tbl[] =
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    size_t len = strlen(in);
    size_t i = 0;
    short j = 0;

    while (i < len && j + 4 < outsz) {
        unsigned long a = (unsigned char)in[i++];
        unsigned long b = (i < len) ? (unsigned char)in[i++] : 0;
        unsigned long c = (i < len) ? (unsigned char)in[i++] : 0;
        size_t rem = len - (i - ((i > len) ? (i - len) : 0));
        unsigned long triple = (a << 16) | (b << 8) | c;
        (void)rem;

        out[j++] = tbl[(triple >> 18) & 0x3F];
        out[j++] = tbl[(triple >> 12) & 0x3F];
        out[j++] = (i - 1 <= len && (len % 3 == 0 || i <= len)) ? tbl[(triple >> 6) & 0x3F] : '=';
        out[j++] = (i <= len) ? tbl[triple & 0x3F] : '=';
    }
    /* Fix padding cleanly using exact length modulo 3 */
    if (len % 3 == 1 && j >= 2) {
        out[j - 2] = '=';
        out[j - 1] = '=';
    } else if (len % 3 == 2 && j >= 1) {
        out[j - 1] = '=';
    }
    out[j] = '\0';
}

static int parse_http_status(const char *hdr) {
    const char *sp = strchr(hdr, ' ');
    if (!sp) return 0;
    while (*sp == ' ') sp++;
    return atoi(sp);
}

static const char *find_header_end(const char *buf, long len, long *sep_len) {
    long i;
    for (i = 0; i + 3 < len; i++) {
        if (buf[i] == '\r' && buf[i + 1] == '\n' && buf[i + 2] == '\r' && buf[i + 3] == '\n') {
            *sep_len = 4;
            return buf + i;
        }
    }
    for (i = 0; i + 1 < len; i++) {
        if (buf[i] == '\n' && buf[i + 1] == '\n') {
            *sep_len = 2;
            return buf + i;
        }
    }
    return NULL;
}

static OSErr send_http_request(NetConn *conn, const ServerPrefs *prefs,
                               const char *method, const char *path,
                               const char *content_type, const char *body, long body_len) {
    char hdr[1024];
    int n;
    OSErr err;
    unsigned short port = prefs->port ? prefs->port : 8080;

    n = snprintf(hdr, sizeof(hdr),
                 "%s %s HTTP/1.0\r\n"
                 "Host: %s:%u\r\n"
                 "User-Agent: LanDiscClassic/1.0\r\n"
                 "Connection: close\r\n",
                 method, path, prefs->host, (unsigned)port);

    if (prefs->pass[0] && n > 0 && (size_t)n < sizeof(hdr)) {
        char cred[140];
        char b64[200];
        snprintf(cred, sizeof(cred), "%s:%s",
                 prefs->user[0] ? prefs->user : "landisc", prefs->pass);
        base64_encode(cred, b64, (short)sizeof(b64));
        n += snprintf(hdr + n, sizeof(hdr) - (size_t)n,
                      "Authorization: Basic %s\r\n", b64);
    }

    if (body && body_len > 0 && n > 0 && (size_t)n < sizeof(hdr)) {
        n += snprintf(hdr + n, sizeof(hdr) - (size_t)n,
                      "Content-Type: %s\r\n"
                      "Content-Length: %ld\r\n",
                      content_type ? content_type : "application/json", body_len);
    }

    if (n > 0 && (size_t)n + 2 < sizeof(hdr)) {
        hdr[n++] = '\r';
        hdr[n++] = '\n';
        hdr[n] = '\0';
    }

    err = net_send(conn, hdr, (long)n);
    if (err != noErr) return err;
    if (body && body_len > 0) {
        err = net_send(conn, body, body_len);
    }
    return err;
}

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
                     short errsz) {
    NetConn conn;
    OSErr err;
    long total = 0;
    long sep_len = 0;
    const char *sep;
    unsigned short port = prefs->port ? prefs->port : 8080;

    if (out_status) *out_status = 0;
    if (out_len) *out_len = 0;
    if (resp_buf && resp_max > 0) resp_buf[0] = '\0';

    if (!prefs->host[0]) {
        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "No server host configured");
        return false;
    }

    err = net_connect(&conn, prefs->host, port, errbuf, errsz);
    if (err != noErr) return false;

    err = send_http_request(&conn, prefs, method, path, content_type, body, body_len);
    if (err != noErr) {
        net_close(&conn);
        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "HTTP send failed (%d)", (int)err);
        return false;
    }

    while (total < resp_max - 1) {
        long got = 0;
        err = net_recv(&conn, resp_buf + total, resp_max - 1 - total, &got);
        if (err != noErr) {
            if (total > 0) break;
            net_close(&conn);
            if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "HTTP receive failed (%d)", (int)err);
            return false;
        }
        if (got == 0) break;
        total += got;
    }
    net_close(&conn);

    resp_buf[total] = '\0';
    if (total == 0) {
        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "Empty response from server");
        return false;
    }

    if (out_status) *out_status = parse_http_status(resp_buf);
    sep = find_header_end(resp_buf, total, &sep_len);
    if (sep) {
        long hdr_bytes = (long)(sep - resp_buf) + sep_len;
        long body_bytes = total - hdr_bytes;
        if (body_bytes > 0) memmove(resp_buf, resp_buf + hdr_bytes, (size_t)body_bytes);
        resp_buf[body_bytes] = '\0';
        if (out_len) *out_len = body_bytes;
    } else {
        if (out_len) *out_len = total;
    }
    return true;
}

Boolean http_download_to_file(const ServerPrefs *prefs,
                              const char *path,
                              short vref,
                              long dirID,
                              ConstStr255Param filename,
                              int *out_status,
                              long *out_bytes,
                              char *errbuf,
                              short errsz) {
    NetConn conn;
    OSErr err;
    char buf[4096];
    long hdr_fill = 0;
    Boolean got_headers = false;
    short refNum = 0;
    int status = 0;
    long written = 0;
    unsigned short port = prefs->port ? prefs->port : 8080;

    if (out_status) *out_status = 0;
    if (out_bytes) *out_bytes = 0;

    err = net_connect(&conn, prefs->host, port, errbuf, errsz);
    if (err != noErr) return false;

    err = send_http_request(&conn, prefs, "GET", path, NULL, NULL, 0);
    if (err != noErr) {
        net_close(&conn);
        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "HTTP send failed (%d)", (int)err);
        return false;
    }

    for (;;) {
        long got = 0;
        if (!got_headers) {
            err = net_recv(&conn, buf + hdr_fill, (long)sizeof(buf) - 1 - hdr_fill, &got);
            if (err != noErr || got == 0) break;
            hdr_fill += got;
            buf[hdr_fill] = '\0';
            {
                long sep_len = 0;
                const char *sep = find_header_end(buf, hdr_fill, &sep_len);
                if (sep) {
                    long hdr_bytes = (long)(sep - buf) + sep_len;
                    long extra = hdr_fill - hdr_bytes;
                    status = parse_http_status(buf);
                    if (out_status) *out_status = status;
                    if (status < 200 || status >= 300) {
                        net_close(&conn);
                        if (errbuf && errsz > 0) {
                            snprintf(errbuf, (size_t)errsz, "HTTP %d for %s", status, path);
                        }
                        return false;
                    }
                    err = HCreate(vref, dirID, filename, 'LnDs', 'BINA');
                    if (err != noErr && err != dupFNErr) {
                        net_close(&conn);
                        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "Cannot create file (%d)", (int)err);
                        return false;
                    }
                    err = HOpen(vref, dirID, filename, fsWrPerm, &refNum);
                    if (err != noErr) {
                        net_close(&conn);
                        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "Cannot open file (%d)", (int)err);
                        return false;
                    }
                    SetEOF(refNum, 0);
                    got_headers = true;
                    if (extra > 0) {
                        long w = extra;
                        err = FSWrite(refNum, &w, buf + hdr_bytes);
                        if (err != noErr) {
                            FSClose(refNum);
                            net_close(&conn);
                            if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "Write failed (%d)", (int)err);
                            return false;
                        }
                        written += w;
                    }
                } else if (hdr_fill >= (long)sizeof(buf) - 1) {
                    net_close(&conn);
                    if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "HTTP response header too large");
                    return false;
                }
            }
        } else {
            err = net_recv(&conn, buf, (long)sizeof(buf), &got);
            if (err != noErr || got == 0) break;
            {
                long w = got;
                err = FSWrite(refNum, &w, buf);
                if (err != noErr) {
                    FSClose(refNum);
                    net_close(&conn);
                    if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "Write failed (%d)", (int)err);
                    return false;
                }
                written += w;
            }
        }
    }

    if (refNum) FSClose(refNum);
    net_close(&conn);
    if (!got_headers) {
        if (errbuf && errsz > 0) snprintf(errbuf, (size_t)errsz, "Incomplete HTTP response");
        return false;
    }
    if (out_bytes) *out_bytes = written;
    return true;
}

void http_url_encode(const char *src, char *dst, short dstsz) {
    static const char hex[] = "0123456789ABCDEF";
    short j = 0;
    while (*src && j + 1 < dstsz) {
        unsigned char c = (unsigned char)*src++;
        if ((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
            (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~') {
            dst[j++] = (char)c;
        } else if (j + 3 < dstsz) {
            dst[j++] = '%';
            dst[j++] = hex[(c >> 4) & 0x0F];
            dst[j++] = hex[c & 0x0F];
        } else {
            break;
        }
    }
    dst[j] = '\0';
}

void json_escape(const char *src, char *dst, short dstsz) {
    short j = 0;
    while (*src && j + 1 < dstsz) {
        unsigned char c = (unsigned char)*src++;
        if (c == '"' || c == '\\') {
            if (j + 2 >= dstsz) break;
            dst[j++] = '\\';
            dst[j++] = (char)c;
        } else if (c == '\r' || c == '\n' || c == '\t') {
            if (j + 2 >= dstsz) break;
            dst[j++] = '\\';
            dst[j++] = (c == '\r') ? 'r' : ((c == '\n') ? 'n' : 't');
        } else if (c >= 0x20) {
            dst[j++] = (char)c;
        }
    }
    dst[j] = '\0';
}

const char *json_next_object(const char *p, const char *end,
                             const char **obj_start, const char **obj_end) {
    int depth = 0;
    Boolean in_str = false;
    const char *start = NULL;

    while (p < end) {
        char c = *p++;
        if (in_str) {
            if (c == '\\' && p < end) p++;
            else if (c == '"') in_str = false;
            continue;
        }
        if (c == '"') {
            in_str = true;
        } else if (c == '{') {
            if (depth == 0) start = p - 1;
            depth++;
        } else if (c == '}') {
            if (depth > 0) {
                depth--;
                if (depth == 0 && start) {
                    *obj_start = start;
                    *obj_end = p;
                    return p;
                }
            }
        }
    }
    return NULL;
}

static const char *json_find_value(const char *obj_start, const char *obj_end, const char *key) {
    size_t klen = strlen(key);
    const char *p = obj_start;
    int depth = 0;

    while (p < obj_end) {
        char c = *p++;
        if (c == '{' || c == '[') {
            depth++;
            continue;
        }
        if (c == '}' || c == ']') {
            if (depth > 0) depth--;
            continue;
        }
        if (c == '"') {
            const char *ks = p;
            const char *ke;
            while (p < obj_end && *p != '"') {
                if (*p == '\\' && p + 1 < obj_end) p++;
                p++;
            }
            ke = p;
            if (p < obj_end && *p == '"') p++;
            if (depth == 1 && (size_t)(ke - ks) == klen && memcmp(ks, key, klen) == 0) {
                while (p < obj_end && (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n')) p++;
                if (p < obj_end && *p == ':') {
                    p++;
                    while (p < obj_end && (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n')) p++;
                    return p;
                }
            }
        }
    }
    return NULL;
}

Boolean json_get_string(const char *obj_start, const char *obj_end,
                        const char *key, char *out, short outsz) {
    const char *p = json_find_value(obj_start, obj_end, key);
    short j = 0;

    if (!p || p >= obj_end || *p != '"') return false;
    p++;
    while (p < obj_end && *p != '"') {
        char c = *p++;
        if (c == '\\' && p < obj_end) {
            char e = *p++;
            if (e == 'n') c = '\n';
            else if (e == 'r') c = '\r';
            else if (e == 't') c = '\t';
            else c = e;
        }
        if (j + 1 < outsz) out[j++] = c;
    }
    out[j] = '\0';
    return true;
}

Boolean json_get_int(const char *obj_start, const char *obj_end,
                     const char *key, long *out_val) {
    const char *p = json_find_value(obj_start, obj_end, key);
    long sign = 1, val = 0;
    Boolean any = false;

    if (!p || p >= obj_end) return false;
    if (*p == '-') { sign = -1; p++; }
    while (p < obj_end && *p >= '0' && *p <= '9') {
        val = val * 10L + (long)(*p - '0');
        p++;
        any = true;
    }
    if (!any) return false;
    *out_val = sign * val;
    return true;
}
