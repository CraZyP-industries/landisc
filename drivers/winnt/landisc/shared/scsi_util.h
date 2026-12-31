/*
 * scsi_util.h - Clean-room SCSI/MMC-3 CDB builders and Sense-to-NTSTATUS mapping
 *
 * Portable C99: shared by the NT kernel driver (landisc.sys) and Linux unit tests.
 */

#ifndef LANDISC_SCSI_UTIL_H
#define LANDISC_SCSI_UTIL_H

#include "landisc_ioctl.h"

/* Standard SCSI status bytes (SAM-3) */
#define LD_SCSI_STATUS_GOOD            0x00u
#define LD_SCSI_STATUS_CHECK_CONDITION 0x02u
#define LD_SCSI_STATUS_BUSY            0x08u

/* Standard SCSI / MMC-3 opcodes */
#define LD_SCSI_OP_TEST_UNIT_READY     0x00u
#define LD_SCSI_OP_REQUEST_SENSE       0x03u
#define LD_SCSI_OP_INQUIRY             0x12u
#define LD_SCSI_OP_START_STOP_UNIT     0x1Bu
#define LD_SCSI_OP_PREVENT_ALLOW       0x1Eu
#define LD_SCSI_OP_READ_CAPACITY       0x25u
#define LD_SCSI_OP_READ_10             0x28u
#define LD_SCSI_OP_READ_SUBCHANNEL     0x42u
#define LD_SCSI_OP_READ_TOC            0x43u
#define LD_SCSI_OP_READ_CD             0xBEu

/* Windows TRACK_MODE_TYPE values (ntddcdrm.h) */
#define LD_TRACK_MODE_YELLOW_MODE2     0u
#define LD_TRACK_MODE_XA_FORM2         1u
#define LD_TRACK_MODE_CDDA             2u
#define LD_TRACK_MODE_RAW_C2_SUB       3u
#define LD_TRACK_MODE_RAW_C2           4u
#define LD_TRACK_MODE_RAW_SUB          5u

/* Portable NTSTATUS values (public Windows NT status codes) */
#define LD_NTSTATUS_SUCCESS                0x00000000u
#define LD_NTSTATUS_VERIFY_REQUIRED        0x80000016u
#define LD_NTSTATUS_MEDIA_CHANGED          0x8000001Cu
#define LD_NTSTATUS_INVALID_PARAMETER      0xC000000Du
#define LD_NTSTATUS_INVALID_DEVICE_REQUEST 0xC0000010u
#define LD_NTSTATUS_NO_MEDIA_IN_DEVICE     0xC0000013u
#define LD_NTSTATUS_DEVICE_DATA_ERROR      0xC000003Eu
#define LD_NTSTATUS_DEVICE_NOT_READY       0xC00000A3u
#define LD_NTSTATUS_DEVICE_BUSY            0x80000011u
#define LD_NTSTATUS_IO_DEVICE_ERROR        0xC0000185u
#define LD_NTSTATUS_MEDIA_WRITE_PROTECTED  0xC00000A2u

typedef struct _LANDISC_SENSE_INFO {
    ld_u8  ResponseCode;
    ld_u8  SenseKey;
    ld_u8  Asc;
    ld_u8  Ascq;
    ld_u8  InfoValid;
    ld_u8  Reserved[3];
    ld_u32 Information;
} LANDISC_SENSE_INFO;

/* Big-endian helpers */
ld_u16 ld_be16(const ld_u8 *p);
ld_u32 ld_be32(const ld_u8 *p);
void   ld_put_be16(ld_u8 *p, ld_u16 v);
void   ld_put_be32(ld_u8 *p, ld_u32 v);

/* CDB builders */
void ld_cdb_test_unit_ready(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len);
void ld_cdb_inquiry(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len, ld_u8 alloc_len);
void ld_cdb_read_capacity(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len);
void ld_cdb_read10(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len, ld_u32 lba, ld_u16 blocks);
int  ld_cdb_read_cd(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len,
                    ld_u32 lba, ld_u32 blocks, ld_u32 track_mode,
                    ld_u32 *out_sector_bytes);
void ld_cdb_read_toc(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len,
                     ld_u8 msf, ld_u8 format, ld_u8 track_or_session, ld_u16 alloc_len);
void ld_cdb_read_subchannel(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len,
                            ld_u8 msf, ld_u8 subq, ld_u8 format, ld_u8 track, ld_u16 alloc_len);
void ld_cdb_start_stop(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len, ld_u8 load_eject, ld_u8 start);
void ld_cdb_prevent_allow(ld_u8 cdb[LANDISC_MAX_CDB], ld_u8 *cdb_len, ld_u8 prevent);

/* Sense parsing and NTSTATUS translation */
int    ld_parse_sense(const ld_u8 *sense, ld_u32 sense_len, LANDISC_SENSE_INFO *out);
ld_u32 ld_sense_to_ntstatus(ld_u8 scsi_status, const ld_u8 *sense, ld_u32 sense_len);

#endif /* LANDISC_SCSI_UTIL_H */
