/*
 * landisc9x_vxd.c - Clean-room Windows 95/98/ME Ring-0 VxD / IOS Port Driver Core
 *
 * Compiles both as freestanding 32-bit i386 VxD code (packed into LANDISC.VXD /
 * LANDISC.PDR by le_pack.py) and as portable C99 for Linux unit tests.
 *
 * License: MIT (CraZyP LanDisc)
 */

#include "../shared/landisc9x_ioctl.h"
#include "../shared/scsi9x_util.h"

/* Public Windows 9x VMM control message codes */
#define VMM_DEVICE_INIT             0x0001u
#define VMM_SYSTEM_EXIT             0x0005u
#define VMM_SYS_DYNAMIC_DEVICE_INIT 0x001Bu
#define VMM_SYS_DYNAMIC_DEVICE_EXIT 0x001Cu
#define VMM_W32_DEVICEIOCONTROL     0x0023u

/* Public Windows 9x VWIN32 DIOCParams layout (passed in ESI on W32_DEVICEIOCONTROL) */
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

/* Simplified clean-room IOS AEP header (public IOS AEP layout) */
typedef struct _LD9X_AEP_HDR {
    uint16_t Func;
    uint16_t Result;
    void    *Ddb;
    uint8_t  Lgn;
    uint8_t  Reserved[3];
} LD9X_AEP_HDR;

/* Simplified clean-room IOS IOR / IOP request descriptor for unit testing & dispatch */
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

typedef struct _LD9X_UNIT_STATE {
    uint32_t Active;
    uint8_t  DriveLetter;
    uint8_t  Reserved[3];
    uint32_t MediaChangeCount;
    uint32_t NextRequestId;

    /* Single-slot pending request / response mailbox */
    uint32_t ReqPending;
    uint32_t ReqInFlight;
    uint32_t ReqCompleted;
    LANDISC9X_SCSI_REQUEST  CurReq;
    LANDISC9X_SCSI_RESPONSE CurResp;
    uint8_t *CallerDataBuf;
    uint32_t CallerDataMax;
} LD9X_UNIT_STATE;

static LD9X_UNIT_STATE g_units[LANDISC9X_MAX_UNITS];
static uint32_t g_initialized = 0;

/* Minimal freestanding memcpy/memset (no libc dependency in ring 0) */
static void vxd_zero(void *dst, uint32_t n) {
    uint8_t *p = (uint8_t *)dst;
    uint32_t i;
    for (i = 0; i < n; i++) p[i] = 0;
}

static void vxd_copy(void *dst, const void *src, uint32_t n) {
    uint8_t *d = (uint8_t *)dst;
    const uint8_t *s = (const uint8_t *)src;
    uint32_t i;
    for (i = 0; i < n; i++) d[i] = s[i];
}

void landisc9x_reset_state(void) {
    vxd_zero(g_units, (uint32_t)sizeof(g_units));
    g_initialized = 1;
}

/* Queue a SCSI CDB on an active unit for the user-mode bridge to execute */
int landisc9x_queue_scsi_req(
    uint32_t unit_index,
    const uint8_t *cdb, uint8_t cdb_len,
    uint32_t data_dir,
    uint8_t *data_buf, uint32_t expected_len,
    uint32_t *out_req_id
) {
    LD9X_UNIT_STATE *u;
    if (unit_index >= LANDISC9X_MAX_UNITS) return -1;
    u = &g_units[unit_index];
    if (!u->Active || u->ReqPending || u->ReqInFlight) return -2;
    if (!cdb || cdb_len == 0 || cdb_len > LANDISC9X_MAX_CDB || expected_len > LANDISC9X_MAX_DATA) {
        return -3;
    }

    u->NextRequestId++;
    if (u->NextRequestId == 0) u->NextRequestId = 1;

    vxd_zero(&u->CurReq, (uint32_t)sizeof(u->CurReq));
    u->CurReq.RequestId       = u->NextRequestId;
    u->CurReq.UnitIndex       = unit_index;
    u->CurReq.DataDirection   = data_dir;
    u->CurReq.ExpectedDataLen = expected_len;
    u->CurReq.TimeoutSeconds  = 30;
    u->CurReq.CdbLength       = cdb_len;
    vxd_copy(u->CurReq.Cdb, cdb, cdb_len);

    u->CallerDataBuf = data_buf;
    u->CallerDataMax = expected_len;
    u->ReqPending    = 1;
    u->ReqInFlight   = 0;
    u->ReqCompleted  = 0;

    if (out_req_id) *out_req_id = u->CurReq.RequestId;
    return 0;
}

/*
 * Translate an IOS IOR into a SCSI CDB and enqueue it for the user-mode bridge.
 * Returns LD9X_IORS_SUCCESS if queued (or handled immediately), or an IORS_* error.
 */
uint16_t landisc9x_handle_ior(LD9X_IOR_DESC *ior) {
    uint8_t cdb[LANDISC9X_MAX_CDB];
    uint8_t cdb_len = 0;
    uint32_t dir = LANDISC9X_DIR_NONE;
    uint32_t exp_len = 0;

    if (!ior || ior->UnitIndex >= LANDISC9X_MAX_UNITS) {
        return LD9X_IORS_INVALID_COMMAND;
    }
    if (!g_units[ior->UnitIndex].Active) {
        ior->Status = LD9X_IORS_NOT_READY;
        return LD9X_IORS_NOT_READY;
    }

    switch (ior->Func) {
    case LD9X_IOR_WRITE:
    case LD9X_IOR_WRITEV:
    case LD9X_IOR_FORMAT:
        ior->Status = LD9X_IORS_WRITE_PROTECT;
        return LD9X_IORS_WRITE_PROTECT;

    case LD9X_IOR_READ:
        if (ior->BlockCount == 0 || ior->BlockCount > 0xFFFFu) {
            ior->Status = LD9X_IORS_INVALID_SECTOR;
            return LD9X_IORS_INVALID_SECTOR;
        }
        ld9x_cdb_read10(cdb, &cdb_len, ior->StartLba, (uint16_t)ior->BlockCount);
        dir = LANDISC9X_DIR_IN;
        exp_len = ior->BlockCount * LANDISC9X_SECTOR_SIZE;
        break;

    case LD9X_IOR_SCSI_PASS_THROUGH:
        if (ior->CdbLength == 0 || ior->CdbLength > LANDISC9X_MAX_CDB) {
            ior->Status = LD9X_IORS_INVALID_COMMAND;
            return LD9X_IORS_INVALID_COMMAND;
        }
        vxd_copy(cdb, ior->Cdb, ior->CdbLength);
        cdb_len = ior->CdbLength;
        dir = (ior->DataLength > 0) ? LANDISC9X_DIR_IN : LANDISC9X_DIR_NONE;
        exp_len = ior->DataLength;
        break;

    case LD9X_IOR_GEN_IOCTL:
        if (ior->SubIoctl == LD9X_CDROM_IOCTL_RAW_READ) {
            uint32_t sec_bytes = 0;
            if (ld9x_cdb_read_cd(cdb, &cdb_len, ior->StartLba, ior->BlockCount,
                                 ior->TrackMode, &sec_bytes) != 0) {
                ior->Status = LD9X_IORS_INVALID_COMMAND;
                return LD9X_IORS_INVALID_COMMAND;
            }
            dir = LANDISC9X_DIR_IN;
            exp_len = ior->BlockCount * sec_bytes;
        } else if (ior->SubIoctl == LD9X_CDROM_IOCTL_READ_TOC) {
            uint16_t alloc = (ior->DataLength > 0xFFFFu) ? 0xFFFFu : (uint16_t)ior->DataLength;
            ld9x_cdb_read_toc(cdb, &cdb_len, ior->Msf, ior->Format, ior->TrackOrSession, alloc);
            dir = LANDISC9X_DIR_IN;
            exp_len = alloc;
        } else if (ior->SubIoctl == LD9X_CDROM_IOCTL_READ_Q_CHANNEL) {
            uint16_t alloc = (ior->DataLength > 0xFFFFu) ? 0xFFFFu : (uint16_t)ior->DataLength;
            ld9x_cdb_read_subchannel(cdb, &cdb_len, ior->Msf, 1, ior->Format, ior->TrackOrSession, alloc);
            dir = LANDISC9X_DIR_IN;
            exp_len = alloc;
        } else {
            ior->Status = LD9X_IORS_INVALID_COMMAND;
            return LD9X_IORS_INVALID_COMMAND;
        }
        break;

    case LD9X_IOR_COMPUTE_GEOM:
    case LD9X_IOR_GET_MEDIA_INFO:
        ld9x_cdb_read_capacity(cdb, &cdb_len);
        dir = LANDISC9X_DIR_IN;
        exp_len = 8;
        break;

    case LD9X_IOR_MEDIA_CHECK:
    case LD9X_IOR_MEDIA_CHECK_RESET:
        ld9x_cdb_test_unit_ready(cdb, &cdb_len);
        dir = LANDISC9X_DIR_NONE;
        exp_len = 0;
        break;

    case LD9X_IOR_EJECT_MEDIA:
        ld9x_cdb_start_stop(cdb, &cdb_len, 1, 0);
        dir = LANDISC9X_DIR_NONE;
        exp_len = 0;
        break;

    case LD9X_IOR_LOCK_MEDIA:
        ld9x_cdb_prevent_allow(cdb, &cdb_len, 1);
        dir = LANDISC9X_DIR_NONE;
        exp_len = 0;
        break;

    case LD9X_IOR_UNLOCK_MEDIA:
        ld9x_cdb_prevent_allow(cdb, &cdb_len, 0);
        dir = LANDISC9X_DIR_NONE;
        exp_len = 0;
        break;

    default:
        ior->Status = LD9X_IORS_INVALID_COMMAND;
        return LD9X_IORS_INVALID_COMMAND;
    }

    if (landisc9x_queue_scsi_req(ior->UnitIndex, cdb, cdb_len, dir,
                                 ior->DataBuffer, exp_len, (uint32_t *)0) != 0) {
        ior->Status = LD9X_IORS_DEVICE_BUSY;
        return LD9X_IORS_DEVICE_BUSY;
    }

    ior->Status = LD9X_IORS_SUCCESS;
    return LD9X_IORS_SUCCESS;
}

/* Finalize an IOR from the unit's completed SCSI response */
uint16_t landisc9x_finish_ior(LD9X_IOR_DESC *ior) {
    LD9X_UNIT_STATE *u;
    uint16_t st;

    if (!ior || ior->UnitIndex >= LANDISC9X_MAX_UNITS) {
        return LD9X_IORS_INVALID_COMMAND;
    }
    u = &g_units[ior->UnitIndex];
    if (!u->ReqCompleted) {
        return LD9X_IORS_NOT_READY;
    }

    if (u->CurResp.TransportStatus != LANDISC9X_XPORT_OK) {
        ior->Status = LD9X_IORS_NOT_READY;
        u->ReqCompleted = 0;
        return LD9X_IORS_NOT_READY;
    }

    ior->ScsiStatus  = u->CurResp.ScsiStatus;
    ior->SenseLength = u->CurResp.SenseLength;
    if (u->CurResp.SenseLength > 0) {
        uint32_t n = u->CurResp.SenseLength;
        if (n > LANDISC9X_MAX_SENSE) n = LANDISC9X_MAX_SENSE;
        vxd_copy(ior->SenseData, u->CurResp.SenseData, n);
    }
    ior->DataLength = u->CurResp.DataLength;

    st = ld9x_sense_to_iors(u->CurResp.ScsiStatus, u->CurResp.SenseData, u->CurResp.SenseLength);
    if (st == LD9X_IORS_MEDIA_CHANGED) {
        u->MediaChangeCount++;
    }
    ior->Status = st;
    u->ReqCompleted = 0;
    return st;
}

/* IOS Async Event Packet (AEP) dispatcher */
void landisc9x_handle_aep(LD9X_AEP_HDR *aep) {
    if (!aep) return;
    switch (aep->Func) {
    case LD9X_AEP_INITIALIZE:
        if (!g_initialized) landisc9x_reset_state();
        aep->Result = LD9X_AEP_SUCCESS;
        break;
    case LD9X_AEP_DEVICE_INQUIRY:
    case LD9X_AEP_CONFIG_DCB:
    case LD9X_AEP_UNCONFIG_DCB:
    case LD9X_AEP_BOOT_COMPLETE:
    case LD9X_AEP_SYSTEM_SHUTDOWN:
        aep->Result = LD9X_AEP_SUCCESS;
        break;
    default:
        aep->Result = LD9X_AEP_SUCCESS;
        break;
    }
}

/* W32_DEVICEIOCONTROL handler (returns 0 on success, non-zero Win32 error on failure) */
uint32_t landisc9x_handle_dioc(LD9X_DIOC_PARAMS *p) {
    uint32_t code;

    if (!p) return 87u; /* ERROR_INVALID_PARAMETER */
    if (!g_initialized) landisc9x_reset_state();

    code = p->dwIoControlCode;

    /* VWIN32 sends these for CreateFile/CloseHandle, which carry no caller buffers,
     * so the pointer members of the packet must not be touched. */
    if (code == LANDISC9X_DIOC_GETVERSION || code == LANDISC9X_DIOC_CLOSEHANDLE) {
        return 0u;
    }
    if (p->lpcbBytesReturned) *(p->lpcbBytesReturned) = 0;

    switch (code) {
    case IOCTL_LANDISC9X_ATTACH_UNIT: {
        LANDISC9X_ATTACH_UNIT *in_a, *out_a;
        uint32_t idx = LANDISC9X_MAX_UNITS;
        uint8_t letter;
        if (!p->lpvInBuffer || p->cbInBuffer < sizeof(LANDISC9X_ATTACH_UNIT) ||
            !p->lpvOutBuffer || p->cbOutBuffer < sizeof(LANDISC9X_ATTACH_UNIT)) {
            return 122u; /* ERROR_INSUFFICIENT_BUFFER */
        }
        in_a  = (LANDISC9X_ATTACH_UNIT *)p->lpvInBuffer;
        out_a = (LANDISC9X_ATTACH_UNIT *)p->lpvOutBuffer;
        letter = in_a->DriveLetter;
        if (letter >= 'a' && letter <= 'z') letter = (uint8_t)(letter - 'a' + 'A');
        if (letter != 0 && (letter < 'D' || letter > 'Z')) return 87u;

        if (in_a->UnitIndex == 0xFFFFFFFFu) {
            uint32_t i;
            for (i = 0; i < LANDISC9X_MAX_UNITS; i++) {
                if (!g_units[i].Active) { idx = i; break; }
            }
            if (idx >= LANDISC9X_MAX_UNITS) return 8u; /* ERROR_NOT_ENOUGH_MEMORY */
        } else {
            idx = in_a->UnitIndex;
            if (idx >= LANDISC9X_MAX_UNITS || g_units[idx].Active) return 85u; /* ERROR_ALREADY_ASSIGNED */
        }

        vxd_zero(&g_units[idx], (uint32_t)sizeof(g_units[idx]));
        g_units[idx].Active           = 1;
        g_units[idx].DriveLetter      = letter;
        g_units[idx].MediaChangeCount = 1;

        out_a->UnitIndex   = idx;
        out_a->DriveLetter = letter;
        out_a->Reserved[0] = out_a->Reserved[1] = out_a->Reserved[2] = 0;
        if (p->lpcbBytesReturned) *(p->lpcbBytesReturned) = (uint32_t)sizeof(LANDISC9X_ATTACH_UNIT);
        return 0u;
    }

    case IOCTL_LANDISC9X_DETACH_UNIT: {
        LANDISC9X_UNIT_SELECT *sel;
        if (!p->lpvInBuffer || p->cbInBuffer < sizeof(LANDISC9X_UNIT_SELECT)) return 122u;
        sel = (LANDISC9X_UNIT_SELECT *)p->lpvInBuffer;
        if (sel->UnitIndex >= LANDISC9X_MAX_UNITS || !g_units[sel->UnitIndex].Active) return 2u;
        vxd_zero(&g_units[sel->UnitIndex], (uint32_t)sizeof(g_units[sel->UnitIndex]));
        return 0u;
    }

    case IOCTL_LANDISC9X_FETCH_REQUEST: {
        LANDISC9X_UNIT_SELECT *sel;
        LD9X_UNIT_STATE *u;
        uint32_t extra = 0;
        if (!p->lpvInBuffer || p->cbInBuffer < sizeof(LANDISC9X_UNIT_SELECT) ||
            !p->lpvOutBuffer || p->cbOutBuffer < sizeof(LANDISC9X_SCSI_REQUEST)) {
            return 122u;
        }
        sel = (LANDISC9X_UNIT_SELECT *)p->lpvInBuffer;
        if (sel->UnitIndex >= LANDISC9X_MAX_UNITS) return 87u;
        u = &g_units[sel->UnitIndex];
        if (!u->Active) return 2u;
        if (!u->ReqPending) return 258u; /* WAIT_TIMEOUT (no request pending) */

        if (u->CurReq.DataDirection == LANDISC9X_DIR_OUT) {
            extra = u->CurReq.ExpectedDataLen;
            if (sizeof(LANDISC9X_SCSI_REQUEST) + extra > p->cbOutBuffer) return 122u;
        }
        vxd_copy(p->lpvOutBuffer, &u->CurReq, (uint32_t)sizeof(LANDISC9X_SCSI_REQUEST));
        if (extra > 0 && u->CallerDataBuf) {
            vxd_copy((uint8_t *)p->lpvOutBuffer + sizeof(LANDISC9X_SCSI_REQUEST),
                     u->CallerDataBuf, extra);
        }
        u->ReqPending  = 0;
        u->ReqInFlight = 1;
        if (p->lpcbBytesReturned) {
            *(p->lpcbBytesReturned) = (uint32_t)sizeof(LANDISC9X_SCSI_REQUEST) + extra;
        }
        return 0u;
    }

    case IOCTL_LANDISC9X_COMPLETE_REQUEST: {
        LANDISC9X_SCSI_RESPONSE *resp;
        LD9X_UNIT_STATE *u;
        if (!p->lpvInBuffer || p->cbInBuffer < sizeof(LANDISC9X_SCSI_RESPONSE)) return 122u;
        resp = (LANDISC9X_SCSI_RESPONSE *)p->lpvInBuffer;
        if (resp->UnitIndex >= LANDISC9X_MAX_UNITS) return 87u;
        if (resp->DataLength > LANDISC9X_MAX_DATA ||
            sizeof(LANDISC9X_SCSI_RESPONSE) + resp->DataLength > p->cbInBuffer) {
            return 87u;
        }
        u = &g_units[resp->UnitIndex];
        if (!u->Active || !u->ReqInFlight || u->CurReq.RequestId != resp->RequestId) return 87u;

        vxd_copy(&u->CurResp, resp, (uint32_t)sizeof(LANDISC9X_SCSI_RESPONSE));
        if (u->CurReq.DataDirection == LANDISC9X_DIR_IN &&
            resp->DataLength > 0 && u->CallerDataBuf) {
            uint32_t n = resp->DataLength;
            if (n > u->CallerDataMax) n = u->CallerDataMax;
            vxd_copy(u->CallerDataBuf, (uint8_t *)p->lpvInBuffer + sizeof(LANDISC9X_SCSI_RESPONSE), n);
            u->CurResp.DataLength = n;
        }
        u->ReqInFlight  = 0;
        u->ReqCompleted = 1;
        return 0u;
    }

    case IOCTL_LANDISC9X_NOTIFY_MEDIA_CHANGE: {
        LANDISC9X_UNIT_SELECT *sel;
        if (!p->lpvInBuffer || p->cbInBuffer < sizeof(LANDISC9X_UNIT_SELECT)) return 122u;
        sel = (LANDISC9X_UNIT_SELECT *)p->lpvInBuffer;
        if (sel->UnitIndex >= LANDISC9X_MAX_UNITS || !g_units[sel->UnitIndex].Active) return 2u;
        g_units[sel->UnitIndex].MediaChangeCount++;
        return 0u;
    }

    case IOCTL_LANDISC9X_QUERY_UNITS: {
        LANDISC9X_QUERY_UNITS_OUT *out;
        uint32_t i, cnt = 0;
        if (!p->lpvOutBuffer || p->cbOutBuffer < sizeof(LANDISC9X_QUERY_UNITS_OUT)) return 122u;
        out = (LANDISC9X_QUERY_UNITS_OUT *)p->lpvOutBuffer;
        vxd_zero(out, (uint32_t)sizeof(*out));
        for (i = 0; i < LANDISC9X_MAX_UNITS; i++) {
            if (g_units[i].Active) {
                out->Units[i].Active           = 1;
                out->Units[i].MediaChangeCount = g_units[i].MediaChangeCount;
                out->Units[i].PendingCount     = g_units[i].ReqPending ? 1u : 0u;
                out->Units[i].DriveLetter      = g_units[i].DriveLetter;
                cnt++;
            }
        }
        out->UnitCount = cnt;
        if (p->lpcbBytesReturned) *(p->lpcbBytesReturned) = (uint32_t)sizeof(*out);
        return 0u;
    }

    default:
        return 1u; /* ERROR_INVALID_FUNCTION */
    }
}

/* Main VMM control message dispatcher (called from vxd_entry.S) */
uint32_t landisc9x_vmm_dispatch(uint32_t msg, uint32_t vm_handle, void *dioc_ptr) {
    (void)vm_handle;
    switch (msg) {
    case VMM_DEVICE_INIT:
    case VMM_SYS_DYNAMIC_DEVICE_INIT:
        landisc9x_reset_state();
        return 0u;

    case VMM_SYS_DYNAMIC_DEVICE_EXIT:
    case VMM_SYSTEM_EXIT:
        landisc9x_reset_state();
        return 0u;

    case VMM_W32_DEVICEIOCONTROL:
        return landisc9x_handle_dioc((LD9X_DIOC_PARAMS *)dioc_ptr);

    default:
        return 0u;
    }
}
