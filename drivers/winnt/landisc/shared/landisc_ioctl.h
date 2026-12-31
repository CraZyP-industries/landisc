/*
 * landisc_ioctl.h - Shared kernel/user control protocol for CraZyP LanDisc NT Driver
 *
 * Clean-room MIT implementation. Safe for inclusion from both NT kernel mode
 * (<ntddk.h>) and user-mode / POSIX C99 code (<stdint.h>).
 */

#ifndef LANDISC_IOCTL_H
#define LANDISC_IOCTL_H

#ifdef _NTDDK_
typedef UCHAR     ld_u8;
typedef USHORT    ld_u16;
typedef ULONG     ld_u32;
typedef ULONGLONG ld_u64;
#else
#include <stdint.h>
typedef uint8_t   ld_u8;
typedef uint16_t  ld_u16;
typedef uint32_t  ld_u32;
typedef uint64_t  ld_u64;
#endif

/* Device and pipe names */
#define LANDISC_CTL_DEVICE_NT      L"\\Device\\LanDiscCtl"
#define LANDISC_CTL_SYMLINK_NT     L"\\DosDevices\\LanDiscCtl"
#define LANDISC_CTL_WIN32_PATH     "\\\\.\\LanDiscCtl"
#define LANDISC_CDROM_PREFIX_NT    L"\\Device\\LanDiscCdRom"
#define LANDISC_PIPE_NAME          "\\\\.\\pipe\\LanDiscDrv"

#define LANDISC_SERVICE_DRV_NAME   "LanDiscDrv"
#define LANDISC_SERVICE_SVC_NAME   "LanDiscSvc"

/* Limits */
#define LANDISC_MAX_UNITS          8
#define LANDISC_MAX_CDB            16
#define LANDISC_MAX_SENSE          32
#define LANDISC_MAX_DATA           (256u * 1024u)
#define LANDISC_SECTOR_SIZE        2048u
#define LANDISC_RAW_SECTOR_SIZE    2352u
#define LANDISC_RAW_SUB_SIZE       2448u

/* Data transfer direction flags */
#define LANDISC_DIR_NONE           0u
#define LANDISC_DIR_IN             1u   /* Target -> Host (read) */
#define LANDISC_DIR_OUT            2u   /* Host -> Target (write) */

/* Custom IOCTL codes on \Device\LanDiscCtl */
#ifndef CTL_CODE
#define CTL_CODE(DeviceType, Function, Method, Access) (     ((DeviceType) << 16) | ((Access) << 14) | ((Function) << 2) | (Method))
#define METHOD_BUFFERED   0
#define FILE_ANY_ACCESS   0
#define FILE_READ_ACCESS  1
#define FILE_WRITE_ACCESS 2
#endif

#define FILE_DEVICE_LANDISC        0x8000u

#define IOCTL_LANDISC_ATTACH_UNIT     CTL_CODE(FILE_DEVICE_LANDISC, 0x800, METHOD_BUFFERED, FILE_READ_ACCESS | FILE_WRITE_ACCESS)

#define IOCTL_LANDISC_DETACH_UNIT     CTL_CODE(FILE_DEVICE_LANDISC, 0x801, METHOD_BUFFERED, FILE_READ_ACCESS | FILE_WRITE_ACCESS)

#define IOCTL_LANDISC_FETCH_REQUEST     CTL_CODE(FILE_DEVICE_LANDISC, 0x802, METHOD_BUFFERED, FILE_READ_ACCESS | FILE_WRITE_ACCESS)

#define IOCTL_LANDISC_COMPLETE_REQUEST     CTL_CODE(FILE_DEVICE_LANDISC, 0x803, METHOD_BUFFERED, FILE_READ_ACCESS | FILE_WRITE_ACCESS)

#define IOCTL_LANDISC_NOTIFY_MEDIA_CHANGE     CTL_CODE(FILE_DEVICE_LANDISC, 0x804, METHOD_BUFFERED, FILE_WRITE_ACCESS)

#define IOCTL_LANDISC_QUERY_UNITS     CTL_CODE(FILE_DEVICE_LANDISC, 0x805, METHOD_BUFFERED, FILE_READ_ACCESS)

#define IOCTL_LANDISC_READ_TRACE      CTL_CODE(FILE_DEVICE_LANDISC, 0x806, METHOD_BUFFERED, FILE_READ_ACCESS)
#define LANDISC_TRACE_CAP             64

#pragma pack(push, 1)

/* Input/Output for IOCTL_LANDISC_ATTACH_UNIT */
typedef struct _LANDISC_ATTACH_UNIT {
    ld_u32 UnitIndex;      /* 0..LANDISC_MAX_UNITS-1, or 0xFFFFFFFF for auto */
    ld_u8  DriveLetter;    /* 'D'..'Z' (uppercase), or 0 for none/manual */
    ld_u8  Reserved[3];
} LANDISC_ATTACH_UNIT;

/* Input for IOCTL_LANDISC_DETACH_UNIT and IOCTL_LANDISC_NOTIFY_MEDIA_CHANGE */
typedef struct _LANDISC_UNIT_SELECT {
    ld_u32 UnitIndex;
} LANDISC_UNIT_SELECT;

/* Output for IOCTL_LANDISC_QUERY_UNITS */
typedef struct _LANDISC_UNIT_INFO {
    ld_u32 Active;
    ld_u32 MediaChangeCount;
    ld_u8  DriveLetter;
    ld_u8  Reserved[3];
} LANDISC_UNIT_INFO;

typedef struct _LANDISC_QUERY_UNITS_OUT {
    ld_u32            UnitCount;
    LANDISC_UNIT_INFO Units[LANDISC_MAX_UNITS];
} LANDISC_QUERY_UNITS_OUT;

/*
 * Inverted-call request header returned by IOCTL_LANDISC_FETCH_REQUEST.
 * Input buffer to FETCH_REQUEST is LANDISC_UNIT_SELECT (UnitIndex).
 * Output buffer receives LANDISC_SCSI_REQUEST followed by DataOutLength bytes
 * of outgoing data when DataDirection == LANDISC_DIR_OUT.
 */
typedef struct _LANDISC_SCSI_REQUEST {
    ld_u32 RequestId;
    ld_u32 UnitIndex;
    ld_u32 DataDirection;     /* LANDISC_DIR_* */
    ld_u32 ExpectedDataLen;   /* Max DataIn bytes, or DataOut bytes following header */
    ld_u32 TimeoutSeconds;
    ld_u8  CdbLength;
    ld_u8  Reserved[3];
    ld_u8  Cdb[LANDISC_MAX_CDB];
} LANDISC_SCSI_REQUEST;

/*
 * Completion header submitted to IOCTL_LANDISC_COMPLETE_REQUEST.
 * Followed immediately by DataLength bytes of incoming data when
 * DataDirection was LANDISC_DIR_IN.
 */
typedef struct _LANDISC_SCSI_RESPONSE {
    ld_u32 RequestId;
    ld_u32 UnitIndex;
    ld_u32 TransportStatus;   /* 0 = OK, non-zero = transport/disconnect error */
    ld_u32 DataLength;        /* Bytes of DataIn payload following this header */
    ld_u8  ScsiStatus;        /* 0x00 GOOD, 0x02 CHECK CONDITION, etc. */
    ld_u8  SenseLength;       /* 0..LANDISC_MAX_SENSE */
    ld_u8  Reserved[2];
    ld_u8  SenseData[LANDISC_MAX_SENSE];
} LANDISC_SCSI_RESPONSE;

typedef struct _LANDISC_TRACE_ENTRY {
    ld_u32 Seq;
    ld_u8  Major;
    ld_u8  Minor;
    ld_u8  Flags;    /* 0=IRP, 1=SCSI */
    ld_u8  Extra;    /* UnitIndex or CDB[0] */
    ld_u32 Code;     /* IoControlCode or (scsiStatus<<24)|(key<<16)|(asc<<8)|ascq */
    ld_u32 Arg1;     /* InLen / ReadLen */
    ld_u32 Arg2;     /* OutLen / OffsetLow */
    ld_u32 Status;   /* NTSTATUS */
} LANDISC_TRACE_ENTRY;

typedef struct _LANDISC_TRACE_OUT {
    ld_u32 Total;
    ld_u32 Count;
    LANDISC_TRACE_ENTRY Entries[LANDISC_TRACE_CAP];
} LANDISC_TRACE_OUT;

#pragma pack(pop)

/* Transport status codes returned by the user-mode bridge */
#define LANDISC_XPORT_OK           0u
#define LANDISC_XPORT_DISCONNECTED 1u
#define LANDISC_XPORT_TIMEOUT      2u
#define LANDISC_XPORT_PROTOCOL     3u

#endif /* LANDISC_IOCTL_H */
