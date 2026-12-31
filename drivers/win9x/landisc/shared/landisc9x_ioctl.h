/*
 * landisc9x_ioctl.h - Shared Ring-0 VxD/IOS <-> Ring-3 Win9x Bridge Protocol
 *
 * Clean-room MIT implementation for CraZyP LanDisc (Windows 95 / 98 / ME).
 * Zero external OS header dependencies; safe for freestanding i386 VxD builds
 * and POSIX/Win32 C99 builds.
 */

#ifndef LANDISC9X_IOCTL_H
#define LANDISC9X_IOCTL_H

#include <stdint.h>

#define LANDISC9X_VXD_PATH         "\\\\.\\LANDISC.VXD"
#define LANDISC9X_CTL_HOST         "127.0.0.1"
#define LANDISC9X_CTL_PORT         2095u

#define LANDISC9X_MAX_UNITS        8u
#define LANDISC9X_MAX_CDB          16u
#define LANDISC9X_MAX_SENSE        32u
#define LANDISC9X_MAX_DATA         (256u * 1024u)
#define LANDISC9X_SECTOR_SIZE      2048u
#define LANDISC9X_RAW_SECTOR_SIZE  2352u
#define LANDISC9X_RAW_SUB_SIZE     2448u

/* Data transfer directions */
#define LANDISC9X_DIR_NONE         0u
#define LANDISC9X_DIR_IN           1u
#define LANDISC9X_DIR_OUT          2u

/* W32_DEVICEIOCONTROL standard open/close codes (Win9x VWIN32) */
#define LANDISC9X_DIOC_GETVERSION  0u
#define LANDISC9X_DIOC_CLOSEHANDLE 0xFFFFFFFFu

/* Custom W32_DEVICEIOCONTROL codes on \\.\LANDISC.VXD */
#define IOCTL_LANDISC9X_ATTACH_UNIT          0x8001u
#define IOCTL_LANDISC9X_DETACH_UNIT          0x8002u
#define IOCTL_LANDISC9X_FETCH_REQUEST        0x8003u
#define IOCTL_LANDISC9X_COMPLETE_REQUEST     0x8004u
#define IOCTL_LANDISC9X_NOTIFY_MEDIA_CHANGE  0x8005u
#define IOCTL_LANDISC9X_QUERY_UNITS          0x8006u
#define IOCTL_LANDISC9X_QUEUE_CDB            0x8007u

/* Public Windows 9x IOS AEP (Async Event Packet) function codes */
#define LD9X_AEP_INITIALIZE        0x0000u
#define LD9X_AEP_SYSTEM_CRIT_SHUT  0x0001u
#define LD9X_AEP_BOOT_COMPLETE     0x0002u
#define LD9X_AEP_CONFIG_DCB        0x0003u
#define LD9X_AEP_UNCONFIG_DCB      0x0004u
#define LD9X_AEP_IOP_TIMEOUT       0x0005u
#define LD9X_AEP_DEVICE_INQUIRY    0x0006u
#define LD9X_AEP_HALF_SEC          0x0007u
#define LD9X_AEP_1_SEC             0x0008u
#define LD9X_AEP_2_SECS            0x0009u
#define LD9X_AEP_4_SECS            0x000Au
#define LD9X_AEP_DBG_CMD           0x000Bu
#define LD9X_AEP_ASSOCIATE_DCB     0x000Cu
#define LD9X_AEP_REAL_MODE_HANDOFF 0x000Du
#define LD9X_AEP_SYSTEM_SHUTDOWN   0x000Eu
#define LD9X_AEP_UNINITIALIZE      0x000Fu
#define LD9X_AEP_DCB_LOCK          0x0010u
#define LD9X_AEP_MOUNT_NOTIFY      0x0011u
#define LD9X_AEP_CREATE_VRP        0x0012u
#define LD9X_AEP_DESTROY_VRP       0x0013u
#define LD9X_AEP_REFRESH_DRIVE     0x0014u
#define LD9X_AEP_PEND_UNCONFIG_DCB 0x0015u

#define LD9X_AEP_SUCCESS           0x0000u
#define LD9X_AEP_FAILURE           0xFFFFu

/* Public Windows 9x IOS DCB device type */
#define LD9X_DCB_TYPE_CDROM        0x05u

/* Public Windows 9x IOS IOR (I/O Request) function codes */
#define LD9X_IOR_READ              0x0000u
#define LD9X_IOR_WRITE             0x0001u
#define LD9X_IOR_VERIFY            0x0002u
#define LD9X_IOR_CANCEL            0x0003u
#define LD9X_IOR_WRITEV            0x0004u
#define LD9X_IOR_MEDIA_CHECK       0x0005u
#define LD9X_IOR_MEDIA_CHECK_RESET 0x0006u
#define LD9X_IOR_LOAD_MEDIA        0x0007u
#define LD9X_IOR_EJECT_MEDIA       0x0008u
#define LD9X_IOR_LOCK_MEDIA        0x0009u
#define LD9X_IOR_UNLOCK_MEDIA      0x000Au
#define LD9X_IOR_REQUEST_SENSE     0x000Bu
#define LD9X_IOR_COMPUTE_GEOM      0x000Cu
#define LD9X_IOR_GEN_IOCTL         0x000Du
#define LD9X_IOR_FORMAT            0x000Eu
#define LD9X_IOR_SCSI_PASS_THROUGH 0x0013u
#define LD9X_IOR_GET_MEDIA_INFO    0x0016u

/* Public Windows 9x IOS IORS (I/O Request Status) codes */
#define LD9X_IORS_SUCCESS          0x0000u
#define LD9X_IORS_WRITE_PROTECT    0x0011u
#define LD9X_IORS_INVALID_COMMAND  0x0012u
#define LD9X_IORS_NOT_READY        0x0013u
#define LD9X_IORS_MEDIA_CHANGED    0x0014u
#define LD9X_IORS_VOL_NOT_PRESENT  0x0015u
#define LD9X_IORS_UNREC_ERROR      0x0017u
#define LD9X_IORS_INVALID_SECTOR   0x001Au
#define LD9X_IORS_DEVICE_BUSY      0x001Fu
#define LD9X_IORS_ERROR_DESIGNTR   0x0010u

/* Transport status codes returned by the user-mode bridge */
#define LANDISC9X_XPORT_OK           0u
#define LANDISC9X_XPORT_DISCONNECTED 1u
#define LANDISC9X_XPORT_TIMEOUT      2u
#define LANDISC9X_XPORT_PROTOCOL     3u

/* Sub-IOCTL codes for IOR_GEN_IOCTL (CD-ROM raw / TOC / Q-channel) */
#define LD9X_CDROM_IOCTL_RAW_READ       0x0001u
#define LD9X_CDROM_IOCTL_READ_TOC       0x0002u
#define LD9X_CDROM_IOCTL_READ_Q_CHANNEL 0x0003u

#pragma pack(push, 1)

typedef struct _LANDISC9X_ATTACH_UNIT {
    uint32_t UnitIndex;      /* 0..7 or 0xFFFFFFFF for auto */
    uint8_t  DriveLetter;    /* 'D'..'Z' or 0 for IOS auto-assign */
    uint8_t  Reserved[3];
} LANDISC9X_ATTACH_UNIT;

typedef struct _LANDISC9X_UNIT_SELECT {
    uint32_t UnitIndex;
} LANDISC9X_UNIT_SELECT;

typedef struct _LANDISC9X_UNIT_INFO {
    uint32_t Active;
    uint32_t MediaChangeCount;
    uint32_t PendingCount;
    uint8_t  DriveLetter;
    uint8_t  Reserved[3];
} LANDISC9X_UNIT_INFO;

typedef struct _LANDISC9X_QUERY_UNITS_OUT {
    uint32_t            UnitCount;
    LANDISC9X_UNIT_INFO Units[LANDISC9X_MAX_UNITS];
} LANDISC9X_QUERY_UNITS_OUT;

typedef struct _LANDISC9X_SCSI_REQUEST {
    uint32_t RequestId;
    uint32_t UnitIndex;
    uint32_t DataDirection;
    uint32_t ExpectedDataLen;
    uint32_t TimeoutSeconds;
    uint8_t  CdbLength;
    uint8_t  Reserved[3];
    uint8_t  Cdb[LANDISC9X_MAX_CDB];
} LANDISC9X_SCSI_REQUEST;

typedef struct _LANDISC9X_SCSI_RESPONSE {
    uint32_t RequestId;
    uint32_t UnitIndex;
    uint32_t TransportStatus;
    uint32_t DataLength;
    uint8_t  ScsiStatus;
    uint8_t  SenseLength;
    uint8_t  Reserved[2];
    uint8_t  SenseData[LANDISC9X_MAX_SENSE];
} LANDISC9X_SCSI_RESPONSE;

#pragma pack(pop)

#endif /* LANDISC9X_IOCTL_H */
