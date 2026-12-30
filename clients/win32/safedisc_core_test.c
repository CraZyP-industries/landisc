#include <assert.h>
#include <stdio.h>
#include <string.h>
#include "safedisc_core.h"

typedef struct {
    int installed, answer, download_ok, verify_ok, launch_ok;
    int asks, downloads, launches, cleanups, cleaned_launched;
} State;

static int installed(void *c) { return ((State *)c)->installed; }
static int ask(void *c) { State *s=c; s->asks++; return s->answer; }
static int download(void *c) { State *s=c; s->downloads++; return s->download_ok; }
static int verify(void *c) { return ((State *)c)->verify_ok; }
static int launch(void *c) { State *s=c; s->launches++; return s->launch_ok; }
static void cleanup(void *c, int launched) { State *s=c; s->cleanups++; s->cleaned_launched=launched; }

static SdResult run(State *s) {
    SdFlow f;
    f.ctx=s; f.installed=installed; f.ask=ask; f.download=download;
    f.verify=verify; f.launch=launch; f.cleanup=cleanup;
    return sd_run_flow(&f);
}

int main(void) {
    char h[65], block[1000];
    State s = {0,1,1,1,1,0,0,0,0,0};
    int i;
    SdSha256 sha;

    sd_sha256("",0,h);
    assert(strcmp(h,"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")==0);
    sd_sha256("abc",3,h);
    assert(strcmp(h,"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")==0);
    sd_sha256("abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq",56,h);
    assert(strcmp(h,"248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1")==0);
    memset(block,'a',sizeof(block));
    sd_sha256_init(&sha);
    for(i=0;i<1000;i++) sd_sha256_update(&sha,block,sizeof(block));
    sd_sha256_final(&sha,h);
    assert(strcmp(h,"cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0")==0);

    assert(sd_supported_windows(10)); /* Windows 10 and 11 */
    assert(!sd_supported_windows(4));
    assert(!sd_supported_windows(5));
    assert(!sd_supported_windows(6));
    assert(sd_is_marker("SECDRV.SYS"));
    assert(sd_is_marker("clcd16.dll"));
    assert(sd_is_marker("CLCD32.DLL"));
    assert(sd_is_marker("00000001.TMP"));
    assert(sd_is_marker("DrvMgt.dll"));
    assert(!sd_is_marker("cms16.dll"));
    assert(!sd_is_marker("secdrv.sys.bak"));

    assert(sd_should_offer(1,1,0,0,0));
    assert(!sd_should_offer(0,1,0,0,1));
    assert(!sd_should_offer(1,0,0,0,1));
    assert(!sd_should_offer(1,1,1,0,0));
    assert(!sd_should_offer(1,1,1,0,1));
    assert(!sd_should_offer(1,1,0,1,0));
    assert(sd_should_offer(1,1,0,1,1));

    assert(run(&s)==SD_LAUNCHED && s.launches==1 && s.cleanups==1 && s.cleaned_launched);

    s=(State){1,1,1,1,1,0,0,0,0,0};
    assert(run(&s)==SD_ALREADY_INSTALLED && !s.asks && !s.downloads && !s.launches);
    s=(State){0,0,1,1,1,0,0,0,0,0};
    assert(run(&s)==SD_DECLINED && s.asks==1 && !s.downloads && !s.launches);
    s=(State){0,1,0,1,1,0,0,0,0,0};
    assert(run(&s)==SD_DOWNLOAD_FAILED && !s.launches && s.cleanups==1);
    s=(State){0,1,1,0,1,0,0,0,0,0};
    assert(run(&s)==SD_HASH_FAILED && !s.launches && s.cleanups==1 && !s.cleaned_launched);
    s=(State){0,1,1,1,0,0,0,0,0,0};
    assert(run(&s)==SD_LAUNCH_FAILED && s.launches==1 && s.cleanups==1);

    puts("SafeDiscShim client tests passed");
    return 0;
}
