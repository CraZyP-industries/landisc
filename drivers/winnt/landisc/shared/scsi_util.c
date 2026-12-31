/*
 * scsi_util.c - Clean-room SCSI/MMC-3 CDB builders and Sense-to-NTSTATUS mapping
 */

#include "scsi_util.h"

static void ld_zero(ld_u8 *p, ld_u32 n) {
    ld_u32 i;
    for (i = 0; i < n; i++) {
        p[i] = 0;
    }
}

ld_u16 ld_be16(const ld_u8 *p) {
    return (ld_u16)(((ld_u16)p[0] << 8) | (ld_u16)p[1]);
}

ld_u32 ld_be32(const ld_u8 *p) {
    return ((ld_u32)p[0] << 24) | ((ld_u32)p[1] << 16) |
           ((ld_u32)p[2] << 8)  |  (ld_u32)p[3];
}

void ld_put_be16(ld_u8 *p, ld_u16 v) {
    p[0] = (ld_u8)((v >> 8) & 0xFFu);
    p[1] = (ld_u8)(v & 0xFFu);
}

void ld_put_be32(ld_u8 *p, ld_u32 v) {
    p[0] = (ld_u8)((v >> 24) & 0xFFu);
    p[1] = (ld_u8)((v >> 16) & 0xFFu);
    p[2] = (ld_u8)((v >> 8) & 0xFFu);
    p[3] = (ld_u8)(v & 0xFFu);
}

void ld_cdb_test_unit_ready(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len) {
    ld_zero(cdb, LANDISC_MAX_CDB);
    cdb[0] = LD_SCSI_OP_TEST_UNIT_READY;
    *cdb_len = 6;
}

void ld_cdb_inquiry(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len, ld_u8 alloc_len) {
    ld_zero(cdb, LANDISC_MAX_CDB);
    cdb[0] = LD_SCSI_OP_INQUIRY;
    cdb[4] = alloc_len;
    *cdb_len = 6;
}

void ld_cdb_read_capacity(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len) {
    ld_zero(cdb, LANDISC_MAX_CDB);
    cdb[0] = LD_SCSI_OP_READ_CAPACITY;
    *cdb_len = 10;
}

void ld_cdb_read10(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len, ld_u32 lba, ld_u16 blocks) {
    ld_zero(cdb, LANDISC_MAX_CDB);
    cdb[0] = LD_SCSI_OP_READ_10;
    ld_put_be32(&cdb[2], lba);
    ld_put_be16(&cdb[7], blocks);
    *cdb_len = 10;
}

/*
 * Build an MMC-3 READ CD (0xBE) CDB corresponding to Windows IOCTL_CDROM_RAW_READ
 * TrackMode values. Returns 0 on success, -1 on unsupported track_mode.
 */
int ld_cdb_read_cd(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len,
                   ld_u32 lba, ld_u32 blocks, ld_u32 track_mode,
                   ld_u32 *out_sector_bytes) {
    ld_u8 expected_type = 0x00u; /* Any sector type */
    ld_u8 flags = 0xF8u;         /* Sync + Header + UserData + EDC/ECC = 2352 bytes */
    ld_u8 subch = 0x00u;
    ld_u32 sector_bytes = LANDISC_RAW_SECTOR_SIZE;

    if (blocks > 0xFFFFFFu) {
        return -1;
    }

    switch (track_mode) {
    case LD_TRACK_MODE_YELLOW_MODE2:
        expected_type = 0x03u << 2; /* Mode 2 formless */
        flags = 0xF8u;
        sector_bytes = 2352u;
        break;
    case LD_TRACK_MODE_XA_FORM2:
        expected_type = 0x05u << 2; /* Mode 2 Form 2 */
        flags = 0xF8u;
        sector_bytes = 2352u;
        break;
    case LD_TRACK_MODE_CDDA:
        expected_type = 0x01u << 2; /* CD-DA */
        flags = 0xF8u;
        sector_bytes = 2352u;
        break;
    case LD_TRACK_MODE_RAW_SUB:
        expected_type = 0x00u;
        flags = 0xF8u;
        subch = 0x01u; /* Raw P-W subchannel (96 bytes) */
        sector_bytes = 2352u + 96u;
        break;
    case LD_TRACK_MODE_RAW_C2:
        expected_type = 0x00u;
        flags = 0xFAu; /* 2352 + 294 bytes C2 error pointers */
        sector_bytes = 2352u + 294u;
        break;
    case LD_TRACK_MODE_RAW_C2_SUB:
        expected_type = 0x00u;
        flags = 0xFAu;
        subch = 0x01u;
        sector_bytes = 2352u + 294u + 96u;
        break;
    default:
        return -1;
    }

    ld_zero(cdb, LANDISC_MAX_CDB);
    cdb[0] = LD_SCSI_OP_READ_CD;
    cdb[1] = expected_type;
    ld_put_be32(&cdb[2], lba);
    cdb[6] = (ld_u8)((blocks >> 16) & 0xFFu);
    cdb[7] = (ld_u8)((blocks >> 8) & 0xFFu);
    cdb[8] = (ld_u8)(blocks & 0xFFu);
    cdb[9] = flags;
    cdb[10] = subch;
    *cdb_len = 12;

    if (out_sector_bytes) {
        *out_sector_bytes = sector_bytes;
    }
    return 0;
}

void ld_cdb_read_toc(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len,
                     ld_u8 msf, ld_u8 format, ld_u8 track_or_session, ld_u16 alloc_len) {
    ld_zero(cdb, LANDISC_MAX_CDB);
    cdb[0] = LD_SCSI_OP_READ_TOC;
    cdb[1] = msf ? 0x02u : 0x00u;
    cdb[2] = (ld_u8)(format & 0x0Fu);
    cdb[6] = track_or_session;
    ld_put_be16(&cdb[7], alloc_len);
    *cdb_len = 10;
}

void ld_cdb_read_subchannel(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len,
                            ld_u8 msf, ld_u8 subq, ld_u8 format, ld_u8 track, ld_u16 alloc_len) {
    ld_zero(cdb, LANDISC_MAX_CDB);
    cdb[0] = LD_SCSI_OP_READ_SUBCHANNEL;
    cdb[1] = msf ? 0x02u : 0x00u;
    cdb[2] = subq ? 0x40u : 0x00u;
    cdb[3] = format;
    cdb[6] = track;
    ld_put_be16(&cdb[7], alloc_len);
    *cdb_len = 10;
}

void ld_cdb_start_stop(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len, ld_u8 load_eject, ld_u8 start) {
    ld_zero(cdb, LANDISC_MAX_CDB);
    cdb[0] = LD_SCSI_OP_START_STOP_UNIT;
    cdb[4] = (ld_u8)((load_eject ? 0x02u : 0x00u) | (start ? 0x01u : 0x00u));
    *cdb_len = 6;
}

void ld_cdb_prevent_allow(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len, ld_u8 prevent) {
    ld_zero(cdb, LANDISC_MAX_CDB);
    cdb[0] = LD_SCSI_OP_PREVENT_ALLOW;
    cdb[4] = prevent ? 0x01u : 0x00u;
    *cdb_len = 6;
}

int ld_parse_sense(const ld_u8 *sense, ld_u32 sense_len, LANDISC_SENSE_INFO *out) {
    ld_u8 code;

    if (!sense || !out || sense_len < 3) {
        return -1;
    }

    out->ResponseCode = (ld_u8)(sense[0] & 0x7Fu);
    out->SenseKey = 0;
    out->Asc = 0;
    out->Ascq = 0;
    out->InfoValid = 0;
    out->Reserved[0] = out->Reserved[1] = out->Reserved[2] = 0;
    out->Information = 0;

    code = out->ResponseCode;
    if (code == 0x70u || code == 0x71u) {
        /* Fixed-format sense data (SPC-3 section 4.5.3) */
        out->SenseKey = (ld_u8)(sense[2] & 0x0Fu);
        if (sense_len >= 7 && (sense[0] & 0x80u)) {
            out->InfoValid = 1;
            out->Information = ld_be32(&sense[3]);
        }
        if (sense_len >= 13) {
            out->Asc = sense[12];
        }
        if (sense_len >= 14) {
            out->Ascq = sense[13];
        }
        return 0;
    }

    if (code == 0x72u || code == 0x73u) {
        /* Descriptor-format sense data (SPC-3 section 4.5.2) */
        out->SenseKey = (ld_u8)(sense[1] & 0x0Fu);
        out->Asc = sense[2];
        if (sense_len >= 4) {
            out->Ascq = sense[3];
        }
        return 0;
    }

    return -1;
}

ld_u32 ld_sense_to_ntstatus(ld_u8 scsi_status, const ld_u8 *sense, ld_u32 sense_len) {
    LANDISC_SENSE_INFO info;

    if (scsi_status == LD_SCSI_STATUS_GOOD) {
        return LD_NTSTATUS_SUCCESS;
    }
    if (scsi_status == LD_SCSI_STATUS_BUSY) {
        return LD_NTSTATUS_DEVICE_BUSY;
    }
    if (scsi_status != LD_SCSI_STATUS_CHECK_CONDITION) {
        return LD_NTSTATUS_IO_DEVICE_ERROR;
    }
    if (ld_parse_sense(sense, sense_len, &info) != 0) {
        return LD_NTSTATUS_IO_DEVICE_ERROR;
    }

    switch (info.SenseKey) {
    case 0x00u: /* NO SENSE */
    case 0x01u: /* RECOVERED ERROR */
        return LD_NTSTATUS_SUCCESS;

    case 0x02u: /* NOT READY */
        if (info.Asc == 0x3Au) {
            return LD_NTSTATUS_NO_MEDIA_IN_DEVICE;
        }
        return LD_NTSTATUS_DEVICE_NOT_READY;

    case 0x03u: /* MEDIUM ERROR */
        /* 03/11/00..05: Unrecovered / L-EC uncorrectable read error */
        return LD_NTSTATUS_DEVICE_DATA_ERROR;

    case 0x05u: /* ILLEGAL REQUEST */
        if (info.Asc == 0x21u) { /* Logical block address out of range */
            return LD_NTSTATUS_INVALID_PARAMETER;
        }
        return LD_NTSTATUS_INVALID_DEVICE_REQUEST;

    case 0x06u: /* UNIT ATTENTION */
        if (info.Asc == 0x28u) { /* Not ready to ready change, medium may have changed */
            return LD_NTSTATUS_VERIFY_REQUIRED;
        }
        return LD_NTSTATUS_MEDIA_CHANGED;

    case 0x07u: /* DATA PROTECT */
        return LD_NTSTATUS_MEDIA_WRITE_PROTECTED;

    default:
        return LD_NTSTATUS_IO_DEVICE_ERROR;
    }
}
