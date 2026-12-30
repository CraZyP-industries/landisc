/* Portable decision and SHA-256 helpers for the optional SafeDiscShim installer. */
#ifndef LANDISC_SAFEDISC_CORE_H
#define LANDISC_SAFEDISC_CORE_H

#include <stddef.h>

#define SD_INSTALLER_NAME "SafeDiscShim_Setup_0.9.0.exe"
#define SD_INSTALLER_PATH "/clients/safediscshim/" SD_INSTALLER_NAME
#define SD_INSTALLER_SHA256 "b4c355ec63047a09c20c286c083fcad1031d47a2c17eac0de12b96d377ec369f"
#define SD_INSTALLER_SIZE 2448502

typedef struct {
    unsigned int h[8];
    unsigned char block[64];
    size_t used;
    unsigned long long bytes;
} SdSha256;

void sd_sha256_init(SdSha256 *s);
void sd_sha256_update(SdSha256 *s, const void *data, size_t len);
void sd_sha256_final(SdSha256 *s, char hex[65]);
void sd_sha256(const void *data, size_t len, char hex[65]);

int sd_supported_windows(unsigned long major);
int sd_is_marker(const char *name);
int sd_should_offer(int supported, int found, int installed, int declined, int manual);

typedef enum {
    SD_DECLINED, SD_ALREADY_INSTALLED, SD_DOWNLOAD_FAILED,
    SD_HASH_FAILED, SD_LAUNCH_FAILED, SD_LAUNCHED
} SdResult;

typedef struct {
    void *ctx;
    int (*installed)(void *ctx);
    int (*ask)(void *ctx);
    int (*download)(void *ctx);
    int (*verify)(void *ctx);
    int (*launch)(void *ctx);
    void (*cleanup)(void *ctx, int launched);
} SdFlow;

SdResult sd_run_flow(const SdFlow *f);

#endif
