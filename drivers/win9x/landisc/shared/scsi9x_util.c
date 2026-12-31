/*
 * scsi9x_util.c - Clean-room SCSI/MMC-3 CDB builders and Sense-to-IOS status mapping
 */

#include "scsi9x_util.h"

static void ld9x_zero(uint8_t *p, uint32_t n) {
    uint32_t i;
    for (i = 0; i < n; i++) p[i] = 0;
}

uint16_t ld9x_be16(const uint8_t *p) {
    return (uint16_t)(((uint16_t)p[0] << 8) | (uint16_t)p[1]);
}

uint32_t ld9x_be32(const uint8_t *p) {
    return ((uint32_t)p[0] << 24) | ((uint32_t)p[1] << 16) |
           ((uint32_t)p[2] << 8)  |  (uint32_t)p[3];
}

void ld9x_put_be16(uint8_t *p, uint16_t v) {
    p[0] = (uint8_t)((v >> 8) & 0xFFu);
    p[1] = (uint8_t)(v & 0xFFu);
}

void ld9x_put_be32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)((v >> 24) & 0xFFu);
    p[1] = (uint8_t)((v >> 16) & 0xFFu);
    p[2] = (uint8_t)((v >> 8) & 0xFFu);
    p[3] = (uint8_t)(v & 0xFFu);
}

void ld9x_cdb_test_unit_ready(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len) {
    ld9x_zero(cdb, LANDISC9X_MAX_CDB);
    cdb[0] = LD9X_SCSI_OP_TEST_UNIT_READY;
    *cdb_len = 6;
}

void ld9x_cdb_inquiry(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len, uint8_t alloc_len) {
    ld9x_zero(cdb, LANDISC9X_MAX_CDB);
    cdb[0] = LD9X_SCSI_OP_INQUIRY;
    cdb[4] = alloc_len;
    *cdb_len = 6;
}

void ld9x_cdb_read_capacity(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len) {
    ld9x_zero(cdb, LANDISC9X_MAX_CDB);
    cdb[0] = LD9X_SCSI_OP_READ_CAPACITY;
    *cdb_len = 10;
}

void ld9x_cdb_read10(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len, uint32_t lba, uint16_t blocks) {
    ld9x_zero(cdb, LANDISC9X_MAX_CDB);
    cdb[0] = LD9X_SCSI_OP_READ_10;
    ld9x_put_be32(&cdb[2], lba);
    ld9x_put_be16(&cdb[7], blocks);
    *cdb_len = 10;
}

int ld9x_cdb_read_cd(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len,
                     uint32_t lba, uint32_t blocks, uint32_t track_mode,
                     uint32_t *out_sector_bytes) {
    uint8_t expected_type = 0x00u;
    uint8_t flags = 0xF8u;
    uint8_t subch = 0x00u;
    uint32_t sector_bytes = LANDISC9X_RAW_SECTOR_SIZE;

    if (blocks > 0xFFFFFFu) {
        return -1;
    }

    switch (track_mode) {
    case LD9X_TRACK_MODE_YELLOW_MODE2:
        expected_type = 0x03u << 2;
        flags = 0xF8u;
        sector_bytes = 2352u;
        break;
    case LD9X_TRACK_MODE_XA_FORM2:
        expected_type = 0x05u << 2;
        flags = 0xF8u;
        sector_bytes = 2352u;
        break;
    case LD9X_TRACK_MODE_CDDA:
        expected_type = 0x01u << 2;
        flags = 0xF8u;
        sector_bytes = 2352u;
        break;
    case LD9X_TRACK_MODE_RAW_SUB:
        expected_type = 0x00u;
        flags = 0xF8u;
        subch = 0x01u;
        sector_bytes = 2352u + 96u;
        break;
    case LD9X_TRACK_MODE_RAW_C2:
        expected_type = 0x00u;
        flags = 0xFAu;
        sector_bytes = 2352u + 294u;
        break;
    case LD9X_TRACK_MODE_RAW_C2_SUB:
        expected_type = 0x00u;
        flags = 0xFAu;
        subch = 0x01u;
        sector_bytes = 2352u + 294u + 96u;
        break;
    default:
        return -1;
    }

    ld9x_zero(cdb, LANDISC9X_MAX_CDB);
    cdb[0] = LD9X_SCSI_OP_READ_CD;
    cdb[1] = expected_type;
    ld9x_put_be32(&cdb[2], lba);
    cdb[6] = (uint8_t)((blocks >> 16) & 0xFFu);
    cdb[7] = (uint8_t)((blocks >> 8) & 0xFFu);
    cdb[8] = (uint8_t)(blocks & 0xFFu);
    cdb[9] = flags;
    cdb[10] = subch;
    *cdb_len = 12;

    if (out_sector_bytes) *out_sector_bytes = sector_bytes;
    return 0;
}

void ld9x_cdb_read_toc(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len,
                       uint8_t msf, uint8_t format, uint8_t track_or_session, uint16_t alloc_len) {
    ld9x_zero(cdb, LANDISC9X_MAX_CDB);
    cdb[0] = LD9X_SCSI_OP_READ_TOC;
    cdb[1] = msf ? 0x02u : 0x00u;
    cdb[2] = (uint8_t)(format & 0x0Fu);
    cdb[6] = track_or_session;
    ld9x_put_be16(&cdb[7], alloc_len);
    *cdb_len = 10;
}

void ld9x_cdb_read_subchannel(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len,
                              uint8_t msf, uint8_t subq, uint8_t format, uint8_t track, uint16_t alloc_len) {
    ld9x_zero(cdb, LANDISC9X_MAX_CDB);
    cdb[0] = LD9X_SCSI_OP_READ_SUBCHANNEL;
    cdb[1] = msf ? 0x02u : 0x00u;
    cdb[2] = subq ? 0x40u : 0x00u;
    cdb[3] = format;
    cdb[6] = track;
    ld9x_put_be16(&cdb[7], alloc_len);
    *cdb_len = 10;
}

void ld9x_cdb_start_stop(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len, uint8_t load_eject, uint8_t start) {
    ld9x_zero(cdb, LANDISC9X_MAX_CDB);
    cdb[0] = LD9X_SCSI_OP_START_STOP_UNIT;
    cdb[4] = (uint8_t)((load_eject ? 0x02u : 0x00u) | (start ? 0x01u : 0x00u));
    *cdb_len = 6;
}

void ld9x_cdb_prevent_allow(uint8_t cdb[LANDISC9X_MAX_CDB], uint8_t *cdb_len, uint8_t prevent) {
    ld9x_zero(cdb, LANDISC9X_MAX_CDB);
    cdb[0] = LD9X_SCSI_OP_PREVENT_ALLOW;
    cdb[4] = prevent ? 0x01u : 0x00u;
    *cdb_len = 6;
}

int ld9x_parse_sense(const uint8_t *sense, uint32_t sense_len, LANDISC9X_SENSE_INFO *out) {
    uint8_t code;

    if (!sense || !out || sense_len < 3) return -1;

    out->ResponseCode = (uint8_t)(sense[0] & 0x7Fu);
    out->SenseKey = 0;
    out->Asc = 0;
    out->Ascq = 0;
    out->InfoValid = 0;
    out->Reserved[0] = out->Reserved[1] = out->Reserved[2] = 0;
    out->Information = 0;

    code = out->ResponseCode;
    if (code == 0x70u || code == 0x71u) {
        out->SenseKey = (uint8_t)(sense[2] & 0x0Fu);
        if (sense_len >= 7 && (sense[0] & 0x80u)) {
            out->InfoValid = 1;
            out->Information = ld9x_be32(&sense[3]);
        }
        if (sense_len >= 13) out->Asc = sense[12];
        if (sense_len >= 14) out->Ascq = sense[13];
        return 0;
    }

    if (code == 0x72u || code == 0x73u) {
        out->SenseKey = (uint8_t)(sense[1] & 0x0Fu);
        out->Asc = sense[2];
        if (sense_len >= 4) out->Ascq = sense[3];
        return 0;
    }

    return -1;
}

uint16_t ld9x_sense_to_iors(uint8_t scsi_status, const uint8_t *sense, uint32_t sense_len) {
    LANDISC9X_SENSE_INFO info;

    if (scsi_status == LD9X_SCSI_STATUS_GOOD) {
        return LD9X_IORS_SUCCESS;
    }
    if (scsi_status == LD9X_SCSI_STATUS_BUSY) {
        return LD9X_IORS_DEVICE_BUSY;
    }
    if (scsi_status != LD9X_SCSI_STATUS_CHECK_CONDITION) {
        return LD9X_IORS_UNREC_ERROR;
    }
    if (ld9x_parse_sense(sense, sense_len, &info) != 0) {
        return LD9X_IORS_UNREC_ERROR;
    }

    switch (info.SenseKey) {
    case 0x00u:
    case 0x01u:
        return LD9X_IORS_SUCCESS;

    case 0x02u: /* NOT READY */
        if (info.Asc == 0x3Au) {
            return LD9X_IORS_VOL_NOT_PRESENT;
        }
        return LD9X_IORS_NOT_READY;

    case 0x03u: /* MEDIUM ERROR (incl. 03/11/05 bad-EDC sector) */
        return LD9X_IORS_UNREC_ERROR;

    case 0x05u: /* ILLEGAL REQUEST */
        if (info.Asc == 0x21u) {
            return LD9X_IORS_INVALID_SECTOR;
        }
        return LD9X_IORS_INVALID_COMMAND;

    case 0x06u: /* UNIT ATTENTION */
        if (info.Asc == 0x28u) {
            return LD9X_IORS_MEDIA_CHANGED;
        }
        return LD9X_IORS_MEDIA_CHANGED;

    case 0x07u: /* DATA PROTECT */
        return LD9X_IORS_WRITE_PROTECT;

    default:
        return LD9X_IORS_UNREC_ERROR;
    }
}
