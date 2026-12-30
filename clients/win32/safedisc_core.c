#include <string.h>
#include <ctype.h>
#include "safedisc_core.h"

static const unsigned int K[64] = {
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
};

static unsigned int rr(unsigned int x, unsigned int n) { return (x >> n) | (x << (32 - n)); }

static void transform(SdSha256 *s) {
    unsigned int w[64], a, b, c, d, e, f, g, h, t1, t2;
    int i;
    for (i = 0; i < 16; i++) {
        const unsigned char *p = s->block + i * 4;
        w[i] = ((unsigned int)p[0] << 24) | ((unsigned int)p[1] << 16) |
               ((unsigned int)p[2] << 8) | (unsigned int)p[3];
    }
    for (i = 16; i < 64; i++) {
        unsigned int x = rr(w[i-15], 7) ^ rr(w[i-15], 18) ^ (w[i-15] >> 3);
        unsigned int y = rr(w[i-2], 17) ^ rr(w[i-2], 19) ^ (w[i-2] >> 10);
        w[i] = w[i-16] + x + w[i-7] + y;
    }
    a=s->h[0]; b=s->h[1]; c=s->h[2]; d=s->h[3];
    e=s->h[4]; f=s->h[5]; g=s->h[6]; h=s->h[7];
    for (i = 0; i < 64; i++) {
        t1 = h + (rr(e,6) ^ rr(e,11) ^ rr(e,25)) + ((e & f) ^ (~e & g)) + K[i] + w[i];
        t2 = (rr(a,2) ^ rr(a,13) ^ rr(a,22)) + ((a & b) ^ (a & c) ^ (b & c));
        h=g; g=f; f=e; e=d+t1; d=c; c=b; b=a; a=t1+t2;
    }
    s->h[0]+=a; s->h[1]+=b; s->h[2]+=c; s->h[3]+=d;
    s->h[4]+=e; s->h[5]+=f; s->h[6]+=g; s->h[7]+=h;
}

void sd_sha256_init(SdSha256 *s) {
    static const unsigned int init[8] = {
        0x6a09e667,0xbb67ae85,0x3c6ef372,0xa54ff53a,
        0x510e527f,0x9b05688c,0x1f83d9ab,0x5be0cd19
    };
    memset(s, 0, sizeof(*s));
    memcpy(s->h, init, sizeof(init));
}

void sd_sha256_update(SdSha256 *s, const void *data, size_t len) {
    const unsigned char *p = (const unsigned char *)data;
    s->bytes += len;
    while (len > 0) {
        size_t n = 64 - s->used;
        if (n > len) n = len;
        memcpy(s->block + s->used, p, n);
        s->used += n; p += n; len -= n;
        if (s->used == 64) { transform(s); s->used = 0; }
    }
}

void sd_sha256_final(SdSha256 *s, char hex[65]) {
    unsigned long long bits = s->bytes * 8;
    unsigned char pad[72];
    size_t n = s->used < 56 ? 56 - s->used : 120 - s->used;
    int i;
    memset(pad, 0, sizeof(pad));
    pad[0] = 0x80;
    for (i = 0; i < 8; i++) pad[n+i] = (unsigned char)(bits >> (56 - 8*i));
    sd_sha256_update(s, pad, n + 8);
    for (i = 0; i < 8; i++) {
        static const char digits[] = "0123456789abcdef";
        int j;
        for (j = 0; j < 8; j++) hex[i*8+j] = digits[(s->h[i] >> (28 - 4*j)) & 15];
    }
    hex[64] = 0;
}

void sd_sha256(const void *data, size_t len, char hex[65]) {
    SdSha256 s;
    sd_sha256_init(&s);
    sd_sha256_update(&s, data, len);
    sd_sha256_final(&s, hex);
}

int sd_supported_windows(unsigned long major) { return major == 10; }

int sd_is_marker(const char *name) {
    /* Same SafeDisc file names as internal/appdb/detect.go. */
    static const char *markers[] = {
        "secdrv.sys", "clcd16.dll", "clcd32.dll", "00000001.tmp", "drvmgt.dll"
    };
    size_t i, j;
    for (i = 0; i < sizeof(markers)/sizeof(markers[0]); i++) {
        for (j = 0; name[j] && markers[i][j]; j++) {
            if (tolower((unsigned char)name[j]) != markers[i][j]) break;
        }
        if (!name[j] && !markers[i][j]) return 1;
    }
    return 0;
}

int sd_should_offer(int supported, int found, int installed, int declined, int manual) {
    if (!supported || installed) return 0;
    if (declined && !manual) return 0;
    return found != 0;
}

SdResult sd_run_flow(const SdFlow *f) {
    SdResult result;
    if (f->installed(f->ctx)) return SD_ALREADY_INSTALLED;
    if (!f->ask(f->ctx)) return SD_DECLINED;
    if (f->installed(f->ctx)) return SD_ALREADY_INSTALLED;
    if (!f->download(f->ctx)) result = SD_DOWNLOAD_FAILED;
    else if (!f->verify(f->ctx)) result = SD_HASH_FAILED;
    else if (f->installed(f->ctx)) result = SD_ALREADY_INSTALLED;
    else if (!f->launch(f->ctx)) result = SD_LAUNCH_FAILED;
    else result = SD_LAUNCHED;
    f->cleanup(f->ctx, result == SD_LAUNCHED);
    return result;
}
