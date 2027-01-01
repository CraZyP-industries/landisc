/*
 * test_win9x.c - Clean-room Linux C99 unit, Ring-0 VxD state-machine, and
 * RFC 3720 iSCSI loopback/live integration tests for CraZyP LanDisc Win9x Driver.
 */

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <pthread.h>
#include <sys/socket.h>
#include <netinet/in.h>
#include <arpa/inet.h>

#include "../shared/landisc9x_ioctl.h"
#include "../shared/scsi9x_util.h"
#include "../service/iscsi9x_client.h"

/* Direct declarations for ring-0 VxD core linked into Linux test binary */
typedef struct _LD9X_DIOC_PARAMS {
    uint32_t Internal1;
    uint32_t VMHandle;
    uint32_t Internal2;
    uint32_t dwIoControlCode;
    void    *lpvInBuffer;
    uint32_t cbInBuffer;
    void    *lpvOutBuffer;
    uint32_t cbOutBuffer;
    uint32_t *lpcbBytesReturned;
    void    *lpoOverlapped;
    uint32_t hDevice;
    uint32_t tagProcess;
} LD9X_DIOC_PARAMS;

typedef struct _LD9X_AEP_HDR {
    uint16_t Func;
    uint16_t Result;
    void    *Ddb;
    uint8_t  Lgn;
    uint8_t  Reserved[3];
} LD9X_AEP_HDR;

typedef struct _LD9X_IOR_DESC {
    uint16_t Func;
    uint16_t Status;
    uint32_t UnitIndex;
    uint32_t StartLba;
    uint32_t BlockCount;
    uint32_t SubIoctl;
    uint32_t TrackMode;
    uint8_t  Msf;
    uint8_t  Format;
    uint8_t  TrackOrSession;
    uint8_t  CdbLength;
    uint8_t  Cdb[LANDISC9X_MAX_CDB];
    uint8_t *DataBuffer;
    uint32_t DataLength;
    uint8_t  ScsiStatus;
    uint8_t  SenseLength;
    uint8_t  SenseData[LANDISC9X_MAX_SENSE];
} LD9X_IOR_DESC;

extern uint32_t landisc9x_vmm_dispatch(uint32_t msg, uint32_t vm_handle, void *dioc_ptr);
extern void     landisc9x_handle_aep(LD9X_AEP_HDR *aep);
extern uint16_t landisc9x_handle_ior(LD9X_IOR_DESC *ior);
extern uint16_t landisc9x_finish_ior(LD9X_IOR_DESC *ior);

static int g_passed = 0;

#define CHECK(cond) do {     if (!(cond)) {         fprintf(stderr, "FAIL at %s:%d: %s\n", __FILE__, __LINE__, #cond);         exit(1);     }     g_passed++; } while (0)

static void test_structs_and_cdbs(void) {
    uint8_t cdb[LANDISC9X_MAX_CDB];
    uint8_t len = 0;
    uint32_t sec_bytes = 0;

    CHECK(sizeof(LANDISC9X_ATTACH_UNIT) == 8);
    CHECK(sizeof(LANDISC9X_UNIT_SELECT) == 4);
    CHECK(sizeof(LANDISC9X_SCSI_REQUEST) == 40);
    CHECK(sizeof(LANDISC9X_SCSI_RESPONSE) == 52);

    ld9x_cdb_read10(cdb, &len, 42, 4);
    CHECK(len == 10 && cdb[0] == 0x28 && ld9x_be32(&cdb[2]) == 42 && ld9x_be16(&cdb[7]) == 4);

    CHECK(ld9x_cdb_read_cd(cdb, &len, 100, 1, LD9X_TRACK_MODE_CDDA, &sec_bytes) == 0);
    CHECK(len == 12 && cdb[0] == 0xBE && sec_bytes == 2352u);

    CHECK(ld9x_cdb_read_cd(cdb, &len, 100, 1, LD9X_TRACK_MODE_RAW_SUB, &sec_bytes) == 0);
    CHECK(sec_bytes == 2448u && cdb[10] == 0x01u);

    ld9x_cdb_read_toc(cdb, &len, 1, 2, 0, 804);
    CHECK(len == 10 && cdb[0] == 0x43 && cdb[1] == 0x02 && cdb[2] == 0x02);

    ld9x_cdb_read_subchannel(cdb, &len, 1, 1, 1, 0, 48);
    CHECK(len == 10 && cdb[0] == 0x42 && cdb[2] == 0x40 && cdb[3] == 0x01);
}

static void test_sense_to_iors(void) {
    uint8_t bad_edc[18] = {
        0xF0, 0x00, 0x03, 0x00, 0x00, 0x03, 0x52,
        0x0A, 0x00, 0x00, 0x00, 0x00, 0x11, 0x05, 0, 0, 0, 0
    };
    uint8_t no_media[18] = { 0x70, 0, 0x02, 0,0,0,0, 10, 0,0,0,0, 0x3A, 0, 0,0,0,0 };
    uint8_t media_chg[18] = { 0x70, 0, 0x06, 0,0,0,0, 10, 0,0,0,0, 0x28, 0, 0,0,0,0 };
    uint8_t lba_oor[18] = { 0x70, 0, 0x05, 0,0,0,0, 10, 0,0,0,0, 0x21, 0, 0,0,0,0 };
    LANDISC9X_SENSE_INFO si;

    CHECK(ld9x_parse_sense(bad_edc, sizeof(bad_edc), &si) == 0);
    CHECK(si.SenseKey == 0x03 && si.Asc == 0x11 && si.Ascq == 0x05 && si.Information == 850u);
    CHECK(ld9x_sense_to_iors(LD9X_SCSI_STATUS_CHECK_CONDITION, bad_edc, sizeof(bad_edc)) == LD9X_IORS_UNREC_ERROR);
    CHECK(ld9x_sense_to_iors(LD9X_SCSI_STATUS_CHECK_CONDITION, no_media, sizeof(no_media)) == LD9X_IORS_VOL_NOT_PRESENT);
    CHECK(ld9x_sense_to_iors(LD9X_SCSI_STATUS_CHECK_CONDITION, media_chg, sizeof(media_chg)) == LD9X_IORS_MEDIA_CHANGED);
    CHECK(ld9x_sense_to_iors(LD9X_SCSI_STATUS_CHECK_CONDITION, lba_oor, sizeof(lba_oor)) == LD9X_IORS_INVALID_SECTOR);
    CHECK(ld9x_sense_to_iors(LD9X_SCSI_STATUS_GOOD, NULL, 0) == LD9X_IORS_SUCCESS);
}

static uint32_t call_dioc(uint32_t code, void *inb, uint32_t inl, void *outb, uint32_t outl, uint32_t *retb) {
    LD9X_DIOC_PARAMS p;
    memset(&p, 0, sizeof(p));
    p.dwIoControlCode   = code;
    p.lpvInBuffer       = inb;
    p.cbInBuffer        = inl;
    p.lpvOutBuffer      = outb;
    p.cbOutBuffer       = outl;
    p.lpcbBytesReturned = retb;
    return landisc9x_vmm_dispatch(0x0023u, 0, &p);
}

static void test_vxd_state_machine(void) {
    LD9X_AEP_HDR aep;
    LANDISC9X_ATTACH_UNIT att_in, att_out;
    LANDISC9X_UNIT_SELECT sel;
    LANDISC9X_SCSI_REQUEST req;
    uint32_t retb = 0;

    /* Sys_Critical_Init, Device_Init, Init_Complete, Sys_Dynamic_Device_Init: 0 = carry clear */
    CHECK(landisc9x_vmm_dispatch(0x0000u, 0, NULL) == 0);
    CHECK(landisc9x_vmm_dispatch(0x0001u, 0, NULL) == 0);
    CHECK(landisc9x_vmm_dispatch(0x0002u, 0, NULL) == 0);
    CHECK(landisc9x_vmm_dispatch(0x001Bu, 0, NULL) == 0);

    /* CreateFile / CloseHandle must succeed without writing through the packet's pointers */
    retb = 0xA5A5A5A5u;
    CHECK(call_dioc(LANDISC9X_DIOC_GETVERSION, NULL, 0, NULL, 0, &retb) == 0);
    CHECK(call_dioc(LANDISC9X_DIOC_CLOSEHANDLE, NULL, 0, NULL, 0, &retb) == 0);
    CHECK(retb == 0xA5A5A5A5u);

    /* IOS AEP_INITIALIZE */
    memset(&aep, 0, sizeof(aep));
    aep.Func = LD9X_AEP_INITIALIZE;
    landisc9x_handle_aep(&aep);
    CHECK(aep.Result == LD9X_AEP_SUCCESS);

    /* Attach unit 0 on drive E: */
    att_in.UnitIndex = 0xFFFFFFFFu;
    att_in.DriveLetter = 'e';
    CHECK(call_dioc(IOCTL_LANDISC9X_ATTACH_UNIT, &att_in, sizeof(att_in), &att_out, sizeof(att_out), &retb) == 0);
    CHECK(att_out.UnitIndex == 0 && att_out.DriveLetter == 'E');

    /* Write must be rejected with WRITE_PROTECT */
    {
        LD9X_IOR_DESC wior;
        memset(&wior, 0, sizeof(wior));
        wior.Func = LD9X_IOR_WRITE;
        wior.UnitIndex = 0;
        CHECK(landisc9x_handle_ior(&wior) == LD9X_IORS_WRITE_PROTECT);
    }

    /* Raw 2352-byte READ CD via IOR_GEN_IOCTL -> fetch -> complete -> verify data */
    {
        uint8_t dst[2352];
        uint8_t resp_pkt[sizeof(LANDISC9X_SCSI_RESPONSE) + 2352];
        LANDISC9X_SCSI_RESPONSE *resp = (LANDISC9X_SCSI_RESPONSE *)resp_pkt;
        LD9X_IOR_DESC ior;

        memset(&ior, 0, sizeof(ior));
        ior.Func       = LD9X_IOR_GEN_IOCTL;
        ior.UnitIndex  = 0;
        ior.SubIoctl   = LD9X_CDROM_IOCTL_RAW_READ;
        ior.StartLba   = 16;
        ior.BlockCount = 1;
        ior.TrackMode  = LD9X_TRACK_MODE_CDDA;
        ior.DataBuffer = dst;
        ior.DataLength = sizeof(dst);
        CHECK(landisc9x_handle_ior(&ior) == LD9X_IORS_SUCCESS);

        sel.UnitIndex = 0;
        CHECK(call_dioc(IOCTL_LANDISC9X_FETCH_REQUEST, &sel, sizeof(sel), &req, sizeof(req), &retb) == 0);
        CHECK(req.Cdb[0] == 0xBE && req.ExpectedDataLen == 2352);

        memset(resp_pkt, 0, sizeof(resp_pkt));
        resp->RequestId       = req.RequestId;
        resp->UnitIndex       = 0;
        resp->TransportStatus = LANDISC9X_XPORT_OK;
        resp->ScsiStatus      = LD9X_SCSI_STATUS_GOOD;
        resp->DataLength      = 2352;
        resp_pkt[sizeof(*resp) + 0]  = 0x00;
        resp_pkt[sizeof(*resp) + 1]  = 0xFF;
        resp_pkt[sizeof(*resp) + 11] = 0x00;
        CHECK(call_dioc(IOCTL_LANDISC9X_COMPLETE_REQUEST, resp_pkt, sizeof(resp_pkt), NULL, 0, &retb) == 0);
        CHECK(landisc9x_finish_ior(&ior) == LD9X_IORS_SUCCESS);
        CHECK(ior.DataLength == 2352 && dst[0] == 0x00 && dst[1] == 0xFF && dst[11] == 0x00);
    }

    /* Bad-EDC sector via IOR_READ -> CHECK CONDITION 03/11/05 -> IORS_UNREC_ERROR */
    {
        uint8_t dst[2048];
        LANDISC9X_SCSI_RESPONSE resp;
        LD9X_IOR_DESC ior;
        uint8_t bad_edc[18] = {
            0xF0, 0x00, 0x03, 0x00, 0x00, 0x03, 0x52,
            0x0A, 0x00, 0x00, 0x00, 0x00, 0x11, 0x05, 0, 0, 0, 0
        };

        memset(&ior, 0, sizeof(ior));
        ior.Func       = LD9X_IOR_READ;
        ior.UnitIndex  = 0;
        ior.StartLba   = 850;
        ior.BlockCount = 1;
        ior.DataBuffer = dst;
        ior.DataLength = sizeof(dst);
        CHECK(landisc9x_handle_ior(&ior) == LD9X_IORS_SUCCESS);

        sel.UnitIndex = 0;
        CHECK(call_dioc(IOCTL_LANDISC9X_FETCH_REQUEST, &sel, sizeof(sel), &req, sizeof(req), &retb) == 0);
        CHECK(req.Cdb[0] == 0x28 && ld9x_be32(&req.Cdb[2]) == 850u);

        memset(&resp, 0, sizeof(resp));
        resp.RequestId       = req.RequestId;
        resp.UnitIndex       = 0;
        resp.TransportStatus = LANDISC9X_XPORT_OK;
        resp.ScsiStatus      = LD9X_SCSI_STATUS_CHECK_CONDITION;
        resp.SenseLength     = 18;
        memcpy(resp.SenseData, bad_edc, 18);
        CHECK(call_dioc(IOCTL_LANDISC9X_COMPLETE_REQUEST, &resp, sizeof(resp), NULL, 0, &retb) == 0);
        CHECK(landisc9x_finish_ior(&ior) == LD9X_IORS_UNREC_ERROR);
        CHECK(ior.ScsiStatus == LD9X_SCSI_STATUS_CHECK_CONDITION && ior.SenseData[12] == 0x11 && ior.SenseData[13] == 0x05);
    }

    /* Hot-swap media change via IOR_MEDIA_CHECK -> UNIT ATTENTION 06/28/00 -> IORS_MEDIA_CHANGED */
    {
        LANDISC9X_SCSI_RESPONSE resp;
        LANDISC9X_QUERY_UNITS_OUT q;
        LD9X_IOR_DESC ior;
        uint8_t ua[18] = { 0x70, 0, 0x06, 0,0,0,0, 10, 0,0,0,0, 0x28, 0, 0,0,0,0 };

        memset(&ior, 0, sizeof(ior));
        ior.Func = LD9X_IOR_MEDIA_CHECK;
        ior.UnitIndex = 0;
        CHECK(landisc9x_handle_ior(&ior) == LD9X_IORS_SUCCESS);
        sel.UnitIndex = 0;
        CHECK(call_dioc(IOCTL_LANDISC9X_FETCH_REQUEST, &sel, sizeof(sel), &req, sizeof(req), &retb) == 0);
        CHECK(req.Cdb[0] == 0x00);

        memset(&resp, 0, sizeof(resp));
        resp.RequestId = req.RequestId;
        resp.UnitIndex = 0;
        resp.ScsiStatus = LD9X_SCSI_STATUS_CHECK_CONDITION;
        resp.SenseLength = 18;
        memcpy(resp.SenseData, ua, 18);
        CHECK(call_dioc(IOCTL_LANDISC9X_COMPLETE_REQUEST, &resp, sizeof(resp), NULL, 0, &retb) == 0);
        CHECK(landisc9x_finish_ior(&ior) == LD9X_IORS_MEDIA_CHANGED);

        CHECK(call_dioc(IOCTL_LANDISC9X_QUERY_UNITS, NULL, 0, &q, sizeof(q), &retb) == 0);
        CHECK(q.UnitCount == 1 && q.Units[0].MediaChangeCount == 2);
    }

    /* Detach unit 0 */
    sel.UnitIndex = 0;
    CHECK(call_dioc(IOCTL_LANDISC9X_DETACH_UNIT, &sel, sizeof(sel), NULL, 0, &retb) == 0);
}

static int run_live_check(const char *addr, const char *slot) {
    char host[128];
    uint16_t port = 3260;
    char targets[16][256];
    LD9X_ISCSI_SESSION sess;
    LD9X_ISCSI_SCSI_RESULT res;
    uint8_t cdb[LANDISC9X_MAX_CDB], buf[2352];
    uint8_t cdb_len = 0;
    uint32_t sec_bytes = 0;

    if (ld9x_iscsi_parse_hostport(addr, host, sizeof(host), &port) != 0) return 1;

    CHECK(ld9x_iscsi_discover(host, port, 5000, targets, 16) >= 1);
    CHECK(ld9x_iscsi_connect(&sess, host, port, slot, 5000) == 0);

    /* INQUIRY */
    ld9x_cdb_inquiry(cdb, &cdb_len, 36);
    CHECK(ld9x_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC9X_DIR_IN, NULL, 0, buf, 36, &res) == 0);
    CHECK(res.scsi_status == LD9X_SCSI_STATUS_GOOD && (buf[0] & 0x1F) == 0x05);

    /* TEST UNIT READY (clear initial UA) */
    ld9x_cdb_test_unit_ready(cdb, &cdb_len);
    CHECK(ld9x_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC9X_DIR_NONE, NULL, 0, NULL, 0, &res) == 0);
    if (res.scsi_status == LD9X_SCSI_STATUS_CHECK_CONDITION) {
        CHECK(ld9x_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC9X_DIR_NONE, NULL, 0, NULL, 0, &res) == 0);
    }
    CHECK(res.scsi_status == LD9X_SCSI_STATUS_GOOD);

    /* READ CAPACITY */
    ld9x_cdb_read_capacity(cdb, &cdb_len);
    CHECK(ld9x_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC9X_DIR_IN, NULL, 0, buf, 8, &res) == 0);
    CHECK(res.scsi_status == LD9X_SCSI_STATUS_GOOD && ld9x_be32(&buf[4]) == 2048u);

    /* READ TOC */
    ld9x_cdb_read_toc(cdb, &cdb_len, 1, 0, 0, 64);
    CHECK(ld9x_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC9X_DIR_IN, NULL, 0, buf, 64, &res) == 0);
    CHECK(res.scsi_status == LD9X_SCSI_STATUS_GOOD && res.data_in_len >= 12);

    /* READ SUB-CHANNEL */
    ld9x_cdb_read_subchannel(cdb, &cdb_len, 1, 1, 1, 0, 16);
    CHECK(ld9x_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC9X_DIR_IN, NULL, 0, buf, 16, &res) == 0);
    CHECK(res.scsi_status == LD9X_SCSI_STATUS_GOOD && res.data_in_len >= 4);

    /* READ(10) LBA 0 */
    ld9x_cdb_read10(cdb, &cdb_len, 0, 1);
    CHECK(ld9x_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC9X_DIR_IN, NULL, 0, buf, 2048, &res) == 0);
    CHECK(res.scsi_status == LD9X_SCSI_STATUS_GOOD && res.data_in_len == 2048);

    /* READ CD (0xBE) raw 2352-byte LBA 0 */
    CHECK(ld9x_cdb_read_cd(cdb, &cdb_len, 0, 1, LD9X_TRACK_MODE_CDDA, &sec_bytes) == 0);
    CHECK(ld9x_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC9X_DIR_IN, NULL, 0, buf, 2352, &res) == 0);
    CHECK(res.scsi_status == LD9X_SCSI_STATUS_GOOD && res.data_in_len == 2352);

    /* READ(10) bad-EDC LBA 2 -> CHECK CONDITION 03/11/05 -> IORS_UNREC_ERROR */
    ld9x_cdb_read10(cdb, &cdb_len, 2, 1);
    CHECK(ld9x_iscsi_scsi_cmd(&sess, cdb, cdb_len, LANDISC9X_DIR_IN, NULL, 0, buf, 2048, &res) == 0);
    CHECK(res.scsi_status == LD9X_SCSI_STATUS_CHECK_CONDITION && res.sense_len >= 14);
    CHECK(ld9x_sense_to_iors(res.scsi_status, res.sense, res.sense_len) == LD9X_IORS_UNREC_ERROR);
    {
        LANDISC9X_SENSE_INFO si;
        CHECK(ld9x_parse_sense(res.sense, res.sense_len, &si) == 0);
        CHECK(si.SenseKey == 0x03 && si.Asc == 0x11 && si.Ascq == 0x05 && si.Information == 2u);
    }

    ld9x_iscsi_close(&sess);
    printf("Win9x live iSCSI integration checks passed (%d assertions)\n", g_passed);
    return 0;
}

int main(int argc, char **argv) {
    if (argc == 4 && strcmp(argv[1], "--live") == 0) {
        return run_live_check(argv[2], argv[3]);
    }
    test_structs_and_cdbs();
    test_sense_to_iors();
    test_vxd_state_machine();
    printf("All %d Win9x VxD/IOS/SCSI unit assertions passed.\n", g_passed);
    return 0;
}
