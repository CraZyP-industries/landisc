/*
 * Minimal Winsock HTTP/1.0 client + tiny JSON helpers for Windows 95-XP.
 * Uses only Winsock 1.1/2.0 APIs (WSAStartup, gethostbyname, socket, connect,
 * send, recv) - zero IE / WinINet / WinHTTP / Vista+ dependencies.
 */

#include <winsock2.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
#include "http_client.h"

static int g_wsa_ok = 0;

int http_init(void) {
    WSADATA wsa;
    if (g_wsa_ok) return 1;
    if (WSAStartup(MAKEWORD(1, 1), &wsa) == 0) {
        g_wsa_ok = 1;
        return 1;
    }
    return 0;
}

void http_cleanup(void) {
    if (g_wsa_ok) {
        WSACleanup();
        g_wsa_ok = 0;
    }
}

void http_free_response(HttpResponse *resp) {
    if (resp && resp->body) {
        free(resp->body);
        resp->body = NULL;
    }
    if (resp) {
        resp->body_len = 0;
        resp->status_code = 0;
    }
}

static void base64_encode(const char *in, char *out, int out_sz) {
    static const char tbl[] = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    int len = (int)strlen(in);
    int i = 0, o = 0;
    while (i < len && o + 4 < out_sz) {
        unsigned int v = ((unsigned char)in[i++]) << 16;
        int pad = 0;
        if (i < len) v |= ((unsigned char)in[i++]) << 8; else pad++;
        if (i < len) v |= ((unsigned char)in[i++]);      else pad++;
        out[o++] = tbl[(v >> 18) & 63];
        out[o++] = tbl[(v >> 12) & 63];
        out[o++] = (pad >= 2) ? '=' : tbl[(v >> 6) & 63];
        out[o++] = (pad >= 1) ? '=' : tbl[v & 63];
    }
    out[o] = '\0';
}

static int parse_base_url(const char *url, char *host, int host_sz, int *port,
                          char *prefix, int prefix_sz) {
    const char *p = url;
    const char *slash, *colon;
    int hlen;

    *port = 80;
    prefix[0] = '\0';
    if (_strnicmp(p, "http://", 7) == 0) {
        p += 7;
    } else if (_strnicmp(p, "https://", 8) == 0) {
        /* Plain HTTP only on Win95 Winsock */
        p += 8;
        *port = 80;
    }
    slash = strchr(p, '/');
    colon = strchr(p, ':');
    if (colon && (!slash || colon < slash)) {
        hlen = (int)(colon - p);
        *port = atoi(colon + 1);
        if (*port <= 0) *port = 80;
    } else if (slash) {
        hlen = (int)(slash - p);
    } else {
        hlen = (int)strlen(p);
    }
    if (hlen <= 0 || hlen >= host_sz) return 0;
    memcpy(host, p, hlen);
    host[hlen] = '\0';

    if (slash) {
        int plen = (int)strlen(slash);
        while (plen > 0 && slash[plen - 1] == '/') plen--;
        if (plen >= prefix_sz) plen = prefix_sz - 1;
        memcpy(prefix, slash, plen);
        prefix[plen] = '\0';
    }
    return 1;
}

static int http_request_limited(const char *method,
                 const char *base_url,
                 const char *path,
                 const char *password,
                 const char *json_body,
                 HttpResponse *resp,
                 int limit) {
    char host[128], prefix[128], req[1536], auth_hdr[256];
    int port = 80;
    struct hostent *he;
    struct sockaddr_in sa;
    SOCKET sock;
    unsigned long ip;
    int body_len = json_body ? (int)strlen(json_body) : 0;
    int req_len, sent = 0;
    char *raw = NULL;
    int raw_cap = 8192, raw_len = 0;
    char *hdr_end;

    memset(resp, 0, sizeof(*resp));
    if (!g_wsa_ok && !http_init()) return 0;
    if (!parse_base_url(base_url, host, sizeof(host), &port, prefix, sizeof(prefix))) return 0;

    memset(&sa, 0, sizeof(sa));
    sa.sin_family = AF_INET;
    sa.sin_port = htons((unsigned short)port);
    ip = inet_addr(host);
    if (ip != INADDR_NONE) {
        sa.sin_addr.s_addr = ip;
    } else {
        he = gethostbyname(host);
        if (!he || !he->h_addr_list[0]) return 0;
        memcpy(&sa.sin_addr, he->h_addr_list[0], sizeof(sa.sin_addr));
    }

    sock = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (sock == INVALID_SOCKET) return 0;

    /* Set 5-second receive/send timeouts (supported on Winsock 2; harmless if ignored) */
    {
        int timeout_ms = 5000;
        setsockopt(sock, SOL_SOCKET, SO_RCVTIMEO, (const char *)&timeout_ms, sizeof(timeout_ms));
        setsockopt(sock, SOL_SOCKET, SO_SNDTIMEO, (const char *)&timeout_ms, sizeof(timeout_ms));
    }

    if (connect(sock, (struct sockaddr *)&sa, sizeof(sa)) != 0) {
        closesocket(sock);
        return 0;
    }

    auth_hdr[0] = '\0';
    if (password && password[0]) {
        char creds[160], b64[220];
        _snprintf(creds, sizeof(creds), "landisc:%s", password);
        creds[sizeof(creds) - 1] = '\0';
        base64_encode(creds, b64, sizeof(b64));
        _snprintf(auth_hdr, sizeof(auth_hdr), "Authorization: Basic %s\r\n", b64);
    }

    if (body_len > 0) {
        req_len = _snprintf(req, sizeof(req),
            "%s %s%s HTTP/1.0\r\n"
            "Host: %s:%d\r\n"
            "User-Agent: LanDiscTray/1.0\r\n"
            "%s"
            "Content-Type: application/json\r\n"
            "Content-Length: %d\r\n"
            "Connection: close\r\n\r\n"
            "%s",
            method, prefix, path, host, port, auth_hdr, body_len, json_body);
    } else {
        req_len = _snprintf(req, sizeof(req),
            "%s %s%s HTTP/1.0\r\n"
            "Host: %s:%d\r\n"
            "User-Agent: LanDiscTray/1.0\r\n"
            "%s"
            "Content-Length: 0\r\n"
            "Connection: close\r\n\r\n",
            method, prefix, path, host, port, auth_hdr);
    }

    if (req_len <= 0 || req_len >= (int)sizeof(req)) {
        closesocket(sock);
        return 0;
    }

    while (sent < req_len) {
        int n = send(sock, req + sent, req_len - sent, 0);
        if (n <= 0) {
            closesocket(sock);
            return 0;
        }
        sent += n;
    }

    raw = (char *)malloc(raw_cap);
    if (!raw) {
        closesocket(sock);
        return 0;
    }
    for (;;) {
        int n;
        if (raw_len + 2048 >= raw_cap) {
            char *nb;
            if (raw_cap >= limit) break;
            raw_cap *= 2;
            if (raw_cap > limit) raw_cap = limit;
            nb = (char *)realloc(raw, raw_cap);
            if (!nb) break;
            raw = nb;
        }
        n = recv(sock, raw + raw_len, raw_cap - raw_len - 1, 0);
        if (n <= 0) break;
        raw_len += n;
    }
    closesocket(sock);
    raw[raw_len] = '\0';

    if (raw_len < 12 || _strnicmp(raw, "HTTP/", 5) != 0) {
        free(raw);
        return 0;
    }
    {
        char *sp = strchr(raw, ' ');
        if (sp) resp->status_code = atoi(sp + 1);
    }
    hdr_end = strstr(raw, "\r\n\r\n");
    if (!hdr_end) {
        free(raw);
        return 0;
    }
    hdr_end += 4;
    resp->body_len = raw_len - (int)(hdr_end - raw);
    resp->body = (char *)malloc(resp->body_len + 1);
    if (!resp->body) {
        free(raw);
        resp->body_len = 0;
        return 0;
    }
    memcpy(resp->body, hdr_end, resp->body_len);
    resp->body[resp->body_len] = '\0';
    free(raw);
    return 1;
}

int http_request(const char *method,
                 const char *base_url,
                 const char *path,
                 const char *password,
                 const char *json_body,
                 HttpResponse *resp) {
    return http_request_limited(method, base_url, path, password, json_body, resp, 512 * 1024);
}

int http_download_installer(const char *base_url, const char *path, HttpResponse *resp) {
    return http_request_limited("GET", base_url, path, NULL, NULL, resp, 4 * 1024 * 1024);
}

/* ---- Tiny JSON helpers ---- */

static const char *find_json_key(const char *start, const char *end, const char *key) {
    char pat[64];
    int pat_len = _snprintf(pat, sizeof(pat), "\"%s\"", key);
    const char *p = start;
    while (p < end) {
        const char *hit = strstr(p, pat);
        if (!hit || hit >= end) return NULL;
        p = hit + pat_len;
        while (p < end && (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n')) p++;
        if (p < end && *p == ':') {
            p++;
            while (p < end && (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n')) p++;
            return p;
        }
    }
    return NULL;
}

int json_get_string(const char *start, const char *end, const char *key,
                    char *out, int out_sz) {
    const char *p = find_json_key(start, end, key);
    int o = 0;
    out[0] = '\0';
    if (!p || p >= end || *p != '"') return 0;
    p++;
    while (p < end && *p != '"' && o + 1 < out_sz) {
        if (*p == '\\' && p + 1 < end) {
            p++;
            if (*p == 'n') out[o++] = '\n';
            else if (*p == 'r') out[o++] = '\r';
            else if (*p == 't') out[o++] = '\t';
            else out[o++] = *p;
        } else {
            out[o++] = *p;
        }
        p++;
    }
    out[o] = '\0';
    return 1;
}

int json_get_int(const char *start, const char *end, const char *key, int *out) {
    const char *p = find_json_key(start, end, key);
    if (!p || p >= end) return 0;
    if (*p != '-' && !isdigit((unsigned char)*p)) return 0;
    *out = atoi(p);
    return 1;
}

void json_escape(const char *src, char *dst, int dst_sz) {
    int o = 0;
    while (*src && o + 2 < dst_sz) {
        if (*src == '"' || *src == '\\') {
            dst[o++] = '\\';
        }
        dst[o++] = *src++;
    }
    dst[o] = '\0';
}

void url_encode(const char *src, char *dst, int dst_sz) {
    static const char hex[] = "0123456789ABCDEF";
    int o = 0;
    while (*src && o + 4 < dst_sz) {
        unsigned char c = (unsigned char)*src++;
        if (isalnum(c) || c == '-' || c == '_' || c == '.' || c == '~') {
            dst[o++] = (char)c;
        } else {
            dst[o++] = '%';
            dst[o++] = hex[(c >> 4) & 0xF];
            dst[o++] = hex[c & 0xF];
        }
    }
    dst[o] = '\0';
}
