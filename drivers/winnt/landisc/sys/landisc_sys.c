/*
 * landisc_sys.c - Clean-room Windows NT 4.0 / 2000 / XP Virtual CD-ROM Driver
 *
 * Presents up to 8 virtual SCSI/MMC-3 CD-ROM devices (\Device\LanDiscCdRom0..7)
 * backed by the LanDisc user-mode iSCSI bridge service (landiscdrv.exe) via
 * an inverted-call IOCTL queue on \Device\LanDiscCtl.
 *
 * Uses only core NT 4.0 ntoskrnl.exe APIs so the same binary loads cleanly on
 * Windows NT 4.0, Windows 2000, and Windows XP (32-bit x86).
 *
 * License: MIT (CraZyP LanDisc)
 */

#include <ntddk.h>
#include <ntddcdrm.h>
#include <ntdddisk.h>
#include <ntddscsi.h>
#include <ntddstor.h>
#include <mountdev.h>

#include "../shared/landisc_ioctl.h"
#include "../shared/scsi_util.h"

#define LANDISC_POOL_TAG 0x44734E4Cu

/* Fallback definitions for headers that omit newer NT constants on NT 4.0 target */
#ifndef IOCTL_DISK_GET_LENGTH_INFO
#define IOCTL_DISK_GET_LENGTH_INFO CTL_CODE(IOCTL_DISK_BASE, 0x0017, METHOD_BUFFERED, FILE_READ_ACCESS)
typedef struct _LD_GET_LENGTH_INFORMATION {
    LARGE_INTEGER Length;
} LD_GET_LENGTH_INFORMATION;
#else
typedef GET_LENGTH_INFORMATION LD_GET_LENGTH_INFORMATION;
#endif

#ifndef IOCTL_STORAGE_CHECK_VERIFY2
#define IOCTL_STORAGE_CHECK_VERIFY2 CTL_CODE(IOCTL_STORAGE_BASE, 0x0200, METHOD_BUFFERED, FILE_ANY_ACCESS)
#endif

#ifndef IOCTL_CDROM_EJECT_MEDIA
#define IOCTL_CDROM_EJECT_MEDIA CTL_CODE(IOCTL_CDROM_BASE, 0x0202, METHOD_BUFFERED, FILE_READ_ACCESS)
#endif

#ifndef IOCTL_CDROM_MEDIA_REMOVAL
#define IOCTL_CDROM_MEDIA_REMOVAL CTL_CODE(IOCTL_CDROM_BASE, 0x0201, METHOD_BUFFERED, FILE_READ_ACCESS)
#endif

#ifndef IOCTL_DISK_MEDIA_REMOVAL
#define IOCTL_DISK_MEDIA_REMOVAL CTL_CODE(IOCTL_DISK_BASE, 0x0201, METHOD_BUFFERED, FILE_READ_ACCESS)
#endif

#ifndef IOCTL_CDROM_GET_DRIVE_GEOMETRY_EX
#define IOCTL_CDROM_GET_DRIVE_GEOMETRY_EX CTL_CODE(IOCTL_CDROM_BASE, 0x0014, METHOD_BUFFERED, FILE_READ_ACCESS)
#endif

#ifndef IOCTL_DISK_GET_DRIVE_GEOMETRY_EX
#define IOCTL_DISK_GET_DRIVE_GEOMETRY_EX CTL_CODE(IOCTL_DISK_BASE, 0x0028, METHOD_BUFFERED, FILE_ANY_ACCESS)
#endif

typedef enum _LD_DEV_TYPE {
    LD_DEV_CONTROL = 1,
    LD_DEV_CDROM   = 2
} LD_DEV_TYPE;

/* Synchronized single-slot request/response mailbox per virtual CD-ROM unit.
 * Requests to a given CD-ROM unit are serialized by Unit->IoMutex (fast mutex
 * or KMUTEX at PASSIVE_LEVEL), which matches physical CD-ROM behavior and keeps
 * locking simple, deadlock-free, and NT 4.0-safe.
 */
typedef struct _LD_PENDING_REQ {
    ULONG                RequestId;
    ULONG                DataDirection;
    ULONG                ExpectedDataLen;
    ULONG                TimeoutSeconds;
    UCHAR                CdbLength;
    UCHAR                Cdb[LANDISC_MAX_CDB];
    PVOID                DataBuffer;       /* Kernel buffer for DataOut or DataIn */
    ULONG                TransportStatus;
    UCHAR                ScsiStatus;
    UCHAR                SenseLength;
    UCHAR                SenseData[LANDISC_MAX_SENSE];
    ULONG                ActualDataLen;
    BOOLEAN              Pending;          /* Waiting for service to fetch */
    BOOLEAN              InFlight;         /* Fetched by service, awaiting complete */
    BOOLEAN              Completed;        /* Completed by service or aborted */
} LD_PENDING_REQ;

typedef struct _LD_UNIT_EXT {
    LD_DEV_TYPE          DevType;
    ULONG                UnitIndex;
    PDEVICE_OBJECT       DeviceObject;
    BOOLEAN              Active;
    BOOLEAN              Detaching;
    UCHAR                DriveLetter;      /* 'D'..'Z' or 0 */
    ULONG                MediaChangeCount;
    ULONG                NextRequestId;

    WCHAR                DeviceNameBuf[64];
    UNICODE_STRING       DeviceName;
    WCHAR                SymLinkBuf[32];
    UNICODE_STRING       SymLink;
    BOOLEAN              HasSymLink;

    KMUTEX               IoMutex;          /* Serializes SCSI callers on this unit */
    KSPIN_LOCK           StateLock;        /* Protects PendingReq state */
    KEVENT               ReqReadyEvent;    /* Signaled when a request is queued */
    KEVENT               ReqDoneEvent;     /* Signaled when service completes or aborts */
    LD_PENDING_REQ       Req;
} LD_UNIT_EXT, *PLD_UNIT_EXT;

typedef struct _LD_CTL_EXT {
    LD_DEV_TYPE          DevType;
    PDRIVER_OBJECT       DriverObject;
    KMUTEX               UnitsMutex;
    PLD_UNIT_EXT         Units[LANDISC_MAX_UNITS];
    KSPIN_LOCK           TraceLock;
    ULONG                TraceSeq;
    LANDISC_TRACE_ENTRY  Trace[LANDISC_TRACE_CAP];
} LD_CTL_EXT, *PLD_CTL_EXT;

static PDEVICE_OBJECT g_ControlDevice = NULL;

/* Forward declarations */
NTSTATUS NTAPI DriverEntry(PDRIVER_OBJECT DriverObject, PUNICODE_STRING RegistryPath);
static VOID NTAPI LanDiscUnload(PDRIVER_OBJECT DriverObject);
static NTSTATUS NTAPI LanDiscCreateClose(PDEVICE_OBJECT DeviceObject, PIRP Irp);
static NTSTATUS NTAPI LanDiscRead(PDEVICE_OBJECT DeviceObject, PIRP Irp);
static NTSTATUS NTAPI LanDiscDeviceControl(PDEVICE_OBJECT DeviceObject, PIRP Irp);
static NTSTATUS NTAPI LanDiscUnhandledMajor(PDEVICE_OBJECT DeviceObject, PIRP Irp);

static VOID LanDiscTraceRecord(UCHAR major, UCHAR minor, UCHAR flags, UCHAR extra,
                               ULONG code, ULONG arg1, ULONG arg2, NTSTATUS status) {
    PLD_CTL_EXT ctl;
    KIRQL oldIrql;
    ULONG idx;
    if (g_ControlDevice == NULL) return;
    ctl = (PLD_CTL_EXT)g_ControlDevice->DeviceExtension;
    KeAcquireSpinLock(&ctl->TraceLock, &oldIrql);
    ctl->TraceSeq++;
    idx = (ctl->TraceSeq - 1u) % LANDISC_TRACE_CAP;
    ctl->Trace[idx].Seq    = ctl->TraceSeq;
    ctl->Trace[idx].Major  = major;
    ctl->Trace[idx].Minor  = minor;
    ctl->Trace[idx].Flags  = flags;
    ctl->Trace[idx].Extra  = extra;
    ctl->Trace[idx].Code   = code;
    ctl->Trace[idx].Arg1   = arg1;
    ctl->Trace[idx].Arg2   = arg2;
    ctl->Trace[idx].Status = (ULONG)status;
    KeReleaseSpinLock(&ctl->TraceLock, oldIrql);
}

/* Helper: format \Device\LanDiscCdRomN without needing swprintf from CRT */
static VOID LanDiscFormatDeviceName(WCHAR *buf, ULONG unitIndex) {
    static const WCHAR prefix[] = L"\\Device\\LanDiscCdRom";
    ULONG i = 0;
    while (prefix[i] != 0) {
        buf[i] = prefix[i];
        i++;
    }
    buf[i++] = (WCHAR)(L'0' + (unitIndex % 10));
    buf[i] = 0;
}

static VOID LanDiscFormatSymLink(WCHAR *buf, UCHAR letter) {
    static const WCHAR prefix[] = L"\\DosDevices\\";
    ULONG i = 0;
    while (prefix[i] != 0) {
        buf[i] = prefix[i];
        i++;
    }
    buf[i++] = (WCHAR)letter;
    buf[i++] = L':';
    buf[i] = 0;
}

/*
 * Submit one SCSI CDB to the user-mode bridge service for this unit and wait
 * for the response. Must be called at PASSIVE_LEVEL.
 */
static NTSTATUS LanDiscSubmitScsi(
    PLD_UNIT_EXT unit,
    const UCHAR *cdb,
    UCHAR cdbLen,
    ULONG dataDir,
    PVOID dataBuf,
    ULONG expectedDataLen,
    ULONG timeoutSec,
    UCHAR *outScsiStatus,
    UCHAR *outSense,
    UCHAR *outSenseLen,
    ULONG *outDataLen
) {
    KIRQL oldIrql;
    LARGE_INTEGER waitTimeout;
    NTSTATUS waitStatus;
    ULONG xportStatus;

    if (outScsiStatus) *outScsiStatus = LD_SCSI_STATUS_GOOD;
    if (outSenseLen)   *outSenseLen = 0;
    if (outDataLen)    *outDataLen = 0;

    if (!unit->Active || unit->Detaching) {
        return STATUS_DEVICE_NOT_CONNECTED;
    }
    if (cdbLen == 0 || cdbLen > LANDISC_MAX_CDB || expectedDataLen > LANDISC_MAX_DATA) {
        return STATUS_INVALID_PARAMETER;
    }

    KeWaitForSingleObject(&unit->IoMutex, Executive, KernelMode, FALSE, NULL);

    if (!unit->Active || unit->Detaching) {
        KeReleaseMutex(&unit->IoMutex, FALSE);
        return STATUS_DEVICE_NOT_CONNECTED;
    }

    KeAcquireSpinLock(&unit->StateLock, &oldIrql);
    RtlZeroMemory(&unit->Req, sizeof(unit->Req));
    unit->NextRequestId++;
    if (unit->NextRequestId == 0) unit->NextRequestId = 1;
    unit->Req.RequestId       = unit->NextRequestId;
    unit->Req.DataDirection   = dataDir;
    unit->Req.ExpectedDataLen = expectedDataLen;
    unit->Req.TimeoutSeconds  = timeoutSec ? timeoutSec : 30;
    unit->Req.CdbLength       = cdbLen;
    RtlCopyMemory(unit->Req.Cdb, cdb, cdbLen);
    unit->Req.DataBuffer      = dataBuf;
    unit->Req.Pending         = TRUE;
    unit->Req.InFlight        = FALSE;
    unit->Req.Completed       = FALSE;
    KeClearEvent(&unit->ReqDoneEvent);
    KeSetEvent(&unit->ReqReadyEvent, IO_NO_INCREMENT, FALSE);
    KeReleaseSpinLock(&unit->StateLock, oldIrql);

    /* Wait up to timeoutSec + 5s for the user-mode bridge to complete */
    waitTimeout.QuadPart = -((LONGLONG)(unit->Req.TimeoutSeconds + 5) * 10000000LL);
    waitStatus = KeWaitForSingleObject(&unit->ReqDoneEvent, Executive, KernelMode, FALSE, &waitTimeout);

    KeAcquireSpinLock(&unit->StateLock, &oldIrql);
    if (waitStatus == STATUS_TIMEOUT || !unit->Req.Completed) {
        unit->Req.Pending  = FALSE;
        unit->Req.InFlight = FALSE;
        KeReleaseSpinLock(&unit->StateLock, oldIrql);
        KeReleaseMutex(&unit->IoMutex, FALSE);
        return STATUS_IO_TIMEOUT;
    }

    xportStatus = unit->Req.TransportStatus;
    if (outScsiStatus) *outScsiStatus = unit->Req.ScsiStatus;
    if (outSenseLen)   *outSenseLen   = unit->Req.SenseLength;
    if (outSense && unit->Req.SenseLength > 0) {
        ULONG copyLen = unit->Req.SenseLength;
        if (copyLen > LANDISC_MAX_SENSE) copyLen = LANDISC_MAX_SENSE;
        RtlCopyMemory(outSense, unit->Req.SenseData, copyLen);
    }
    if (outDataLen) *outDataLen = unit->Req.ActualDataLen;
    KeReleaseSpinLock(&unit->StateLock, oldIrql);

    KeReleaseMutex(&unit->IoMutex, FALSE);

    if (xportStatus != LANDISC_XPORT_OK) {
        if (xportStatus == LANDISC_XPORT_TIMEOUT) {
            return STATUS_IO_TIMEOUT;
        }
        return STATUS_DEVICE_NOT_CONNECTED;
    }

    return STATUS_SUCCESS;
}

/* Helper: execute a SCSI command and translate SCSI status/sense into NTSTATUS */
static NTSTATUS LanDiscExecScsi(
    PLD_UNIT_EXT unit,
    const UCHAR *cdb,
    UCHAR cdbLen,
    ULONG dataDir,
    PVOID dataBuf,
    ULONG expectedDataLen,
    ULONG *outDataLen
) {
    UCHAR scsiStatus = 0;
    UCHAR sense[LANDISC_MAX_SENSE];
    UCHAR senseLen = 0;
    NTSTATUS status;
    ld_u32 mapped;

    status = LanDiscSubmitScsi(unit, cdb, cdbLen, dataDir, dataBuf, expectedDataLen,
                               30, &scsiStatus, sense, &senseLen, outDataLen);
    if (!NT_SUCCESS(status)) {
        LanDiscTraceRecord(0, 0, 1, cdb[0], 0xFF000000u, expectedDataLen, 0, status);
        return status;
    }

    mapped = ld_sense_to_ntstatus(scsiStatus, sense, senseLen);
    {
        LANDISC_SENSE_INFO si;
        ULONG scode = ((ULONG)scsiStatus << 24);
        if (scsiStatus != LD_SCSI_STATUS_GOOD && ld_parse_sense(sense, senseLen, &si) == 0) {
            scode |= ((ULONG)si.SenseKey << 16) | ((ULONG)si.Asc << 8) | (ULONG)si.Ascq;
        }
        LanDiscTraceRecord(0, 0, 1, cdb[0], scode, expectedDataLen, outDataLen ? *outDataLen : 0, (NTSTATUS)mapped);
    }
    if (mapped == LD_NTSTATUS_VERIFY_REQUIRED || mapped == LD_NTSTATUS_MEDIA_CHANGED) {
        InterlockedIncrement((PLONG)&unit->MediaChangeCount);
        if (unit->DeviceObject->Vpb && (unit->DeviceObject->Vpb->Flags & VPB_MOUNTED)) {
            unit->DeviceObject->Flags |= DO_VERIFY_VOLUME;
        }
    }
    return (NTSTATUS)mapped;
}

/* ---- Control Device IOCTLs ---- */

static NTSTATUS LanDiscAttachUnit(PLD_CTL_EXT ctl, PIRP Irp, PIO_STACK_LOCATION irpSp) {
    LANDISC_ATTACH_UNIT *params;
    ULONG idx;
    UCHAR letter;
    PDEVICE_OBJECT cdDev = NULL;
    PLD_UNIT_EXT unit;
    NTSTATUS status;

    if (irpSp->Parameters.DeviceIoControl.InputBufferLength < sizeof(LANDISC_ATTACH_UNIT) ||
        irpSp->Parameters.DeviceIoControl.OutputBufferLength < sizeof(LANDISC_ATTACH_UNIT)) {
        return STATUS_BUFFER_TOO_SMALL;
    }

    params = (LANDISC_ATTACH_UNIT *)Irp->AssociatedIrp.SystemBuffer;
    letter = params->DriveLetter;
    if (letter >= 'a' && letter <= 'z') {
        letter = (UCHAR)(letter - 'a' + 'A');
    }
    if (letter != 0 && (letter < 'D' || letter > 'Z')) {
        return STATUS_INVALID_PARAMETER;
    }

    KeWaitForSingleObject(&ctl->UnitsMutex, Executive, KernelMode, FALSE, NULL);

    if (params->UnitIndex == 0xFFFFFFFFu) {
        idx = LANDISC_MAX_UNITS;
        for (ULONG i = 0; i < LANDISC_MAX_UNITS; i++) {
            if (ctl->Units[i] == NULL) {
                idx = i;
                break;
            }
        }
        if (idx >= LANDISC_MAX_UNITS) {
            KeReleaseMutex(&ctl->UnitsMutex, FALSE);
            return STATUS_INSUFFICIENT_RESOURCES;
        }
    } else {
        idx = params->UnitIndex;
        if (idx >= LANDISC_MAX_UNITS || ctl->Units[idx] != NULL) {
            KeReleaseMutex(&ctl->UnitsMutex, FALSE);
            return STATUS_OBJECT_NAME_COLLISION;
        }
    }

    {
        WCHAR devNameBuf[64];
        UNICODE_STRING devName;
        LanDiscFormatDeviceName(devNameBuf, idx);
        RtlInitUnicodeString(&devName, devNameBuf);

        status = IoCreateDevice(
            ctl->DriverObject,
            sizeof(LD_UNIT_EXT),
            &devName,
            FILE_DEVICE_CD_ROM,
            FILE_REMOVABLE_MEDIA | FILE_READ_ONLY_DEVICE,
            FALSE,
            &cdDev
        );
        if (!NT_SUCCESS(status)) {
            KeReleaseMutex(&ctl->UnitsMutex, FALSE);
            return status;
        }
    }

    unit = (PLD_UNIT_EXT)cdDev->DeviceExtension;
    RtlZeroMemory(unit, sizeof(LD_UNIT_EXT));
    unit->DevType          = LD_DEV_CDROM;
    unit->UnitIndex        = idx;
    unit->DeviceObject     = cdDev;
    unit->Active           = TRUE;
    unit->Detaching        = FALSE;
    unit->DriveLetter      = letter;
    unit->MediaChangeCount = 1;
    LanDiscFormatDeviceName(unit->DeviceNameBuf, idx);
    RtlInitUnicodeString(&unit->DeviceName, unit->DeviceNameBuf);

    KeInitializeMutex(&unit->IoMutex, 0);
    KeInitializeSpinLock(&unit->StateLock);
    KeInitializeEvent(&unit->ReqReadyEvent, NotificationEvent, FALSE);
    KeInitializeEvent(&unit->ReqDoneEvent, NotificationEvent, FALSE);

    if (letter != 0) {
        LanDiscFormatSymLink(unit->SymLinkBuf, letter);
        RtlInitUnicodeString(&unit->SymLink, unit->SymLinkBuf);
        status = IoCreateSymbolicLink(&unit->SymLink, &unit->DeviceName);
        if (!NT_SUCCESS(status)) {
            IoDeleteDevice(cdDev);
            KeReleaseMutex(&ctl->UnitsMutex, FALSE);
            return status;
        }
        unit->HasSymLink = TRUE;
    }

    cdDev->Flags |= DO_DIRECT_IO;
    cdDev->Flags &= ~DO_DEVICE_INITIALIZING;

    ctl->Units[idx] = unit;
    params->UnitIndex   = idx;
    params->DriveLetter = letter;
    Irp->IoStatus.Information = sizeof(LANDISC_ATTACH_UNIT);

    KeReleaseMutex(&ctl->UnitsMutex, FALSE);
    return STATUS_SUCCESS;
}

static NTSTATUS LanDiscDetachUnitByIndex(PLD_CTL_EXT ctl, ULONG idx) {
    PLD_UNIT_EXT unit;
    KIRQL oldIrql;

    if (idx >= LANDISC_MAX_UNITS) {
        return STATUS_INVALID_PARAMETER;
    }

    KeWaitForSingleObject(&ctl->UnitsMutex, Executive, KernelMode, FALSE, NULL);
    unit = ctl->Units[idx];
    if (unit == NULL) {
        KeReleaseMutex(&ctl->UnitsMutex, FALSE);
        return STATUS_NO_SUCH_DEVICE;
    }

    unit->Detaching = TRUE;
    unit->Active    = FALSE;

    /* Wake any waiting fetcher or in-flight SCSI caller */
    KeAcquireSpinLock(&unit->StateLock, &oldIrql);
    unit->Req.Pending         = FALSE;
    unit->Req.InFlight        = FALSE;
    unit->Req.Completed       = TRUE;
    unit->Req.TransportStatus = LANDISC_XPORT_DISCONNECTED;
    KeSetEvent(&unit->ReqReadyEvent, IO_NO_INCREMENT, FALSE);
    KeSetEvent(&unit->ReqDoneEvent, IO_NO_INCREMENT, FALSE);
    KeReleaseSpinLock(&unit->StateLock, oldIrql);

    if (unit->HasSymLink) {
        IoDeleteSymbolicLink(&unit->SymLink);
        unit->HasSymLink = FALSE;
    }

    ctl->Units[idx] = NULL;
    IoDeleteDevice(unit->DeviceObject);

    KeReleaseMutex(&ctl->UnitsMutex, FALSE);
    return STATUS_SUCCESS;
}

static NTSTATUS LanDiscFetchRequest(PLD_CTL_EXT ctl, PIRP Irp, PIO_STACK_LOCATION irpSp) {
    LANDISC_UNIT_SELECT *sel;
    PLD_UNIT_EXT unit;
    KIRQL oldIrql;
    LARGE_INTEGER pollTimeout;
    NTSTATUS waitStatus;
    ULONG outLen;
    LANDISC_SCSI_REQUEST *outReq;
    ULONG copyBytes = 0;

    if (irpSp->Parameters.DeviceIoControl.InputBufferLength < sizeof(LANDISC_UNIT_SELECT) ||
        irpSp->Parameters.DeviceIoControl.OutputBufferLength < sizeof(LANDISC_SCSI_REQUEST)) {
        return STATUS_BUFFER_TOO_SMALL;
    }

    sel = (LANDISC_UNIT_SELECT *)Irp->AssociatedIrp.SystemBuffer;
    if (sel->UnitIndex >= LANDISC_MAX_UNITS) {
        return STATUS_INVALID_PARAMETER;
    }

    unit = ctl->Units[sel->UnitIndex];
    if (unit == NULL || unit->Detaching) {
        return STATUS_NO_SUCH_DEVICE;
    }

    /* Wait up to 2 seconds for a SCSI request so the service stays responsive */
    pollTimeout.QuadPart = -(2LL * 10000000LL);
    waitStatus = KeWaitForSingleObject(&unit->ReqReadyEvent, Executive, UserMode, FALSE, &pollTimeout);
    if (waitStatus == STATUS_TIMEOUT) {
        return STATUS_TIMEOUT;
    }
    if (!NT_SUCCESS(waitStatus)) {
        return waitStatus;
    }

    if (unit->Detaching || !unit->Active) {
        return STATUS_CANCELLED;
    }

    outLen = irpSp->Parameters.DeviceIoControl.OutputBufferLength;
    outReq = (LANDISC_SCSI_REQUEST *)Irp->AssociatedIrp.SystemBuffer;

    KeAcquireSpinLock(&unit->StateLock, &oldIrql);
    if (!unit->Req.Pending) {
        KeClearEvent(&unit->ReqReadyEvent);
        KeReleaseSpinLock(&unit->StateLock, oldIrql);
        return STATUS_TIMEOUT;
    }

    if (unit->Req.DataDirection == LANDISC_DIR_OUT) {
        if (sizeof(LANDISC_SCSI_REQUEST) + unit->Req.ExpectedDataLen > outLen) {
            KeReleaseSpinLock(&unit->StateLock, oldIrql);
            return STATUS_BUFFER_TOO_SMALL;
        }
        copyBytes = unit->Req.ExpectedDataLen;
    }

    outReq->RequestId       = unit->Req.RequestId;
    outReq->UnitIndex       = unit->UnitIndex;
    outReq->DataDirection   = unit->Req.DataDirection;
    outReq->ExpectedDataLen = unit->Req.ExpectedDataLen;
    outReq->TimeoutSeconds  = unit->Req.TimeoutSeconds;
    outReq->CdbLength       = unit->Req.CdbLength;
    outReq->Reserved[0] = outReq->Reserved[1] = outReq->Reserved[2] = 0;
    RtlCopyMemory(outReq->Cdb, unit->Req.Cdb, LANDISC_MAX_CDB);

    if (copyBytes > 0 && unit->Req.DataBuffer != NULL) {
        RtlCopyMemory((PUCHAR)(outReq + 1), unit->Req.DataBuffer, copyBytes);
    }

    unit->Req.Pending  = FALSE;
    unit->Req.InFlight = TRUE;
    KeClearEvent(&unit->ReqReadyEvent);
    KeReleaseSpinLock(&unit->StateLock, oldIrql);

    Irp->IoStatus.Information = sizeof(LANDISC_SCSI_REQUEST) + copyBytes;
    return STATUS_SUCCESS;
}

static NTSTATUS LanDiscCompleteRequest(PLD_CTL_EXT ctl, PIRP Irp, PIO_STACK_LOCATION irpSp) {
    LANDISC_SCSI_RESPONSE *resp;
    ULONG inLen;
    PLD_UNIT_EXT unit;
    KIRQL oldIrql;

    inLen = irpSp->Parameters.DeviceIoControl.InputBufferLength;
    if (inLen < sizeof(LANDISC_SCSI_RESPONSE)) {
        return STATUS_BUFFER_TOO_SMALL;
    }

    resp = (LANDISC_SCSI_RESPONSE *)Irp->AssociatedIrp.SystemBuffer;
    if (resp->UnitIndex >= LANDISC_MAX_UNITS) {
        return STATUS_INVALID_PARAMETER;
    }
    if (resp->DataLength > LANDISC_MAX_DATA ||
        sizeof(LANDISC_SCSI_RESPONSE) + resp->DataLength > inLen) {
        return STATUS_INVALID_PARAMETER;
    }

    unit = ctl->Units[resp->UnitIndex];
    if (unit == NULL) {
        return STATUS_NO_SUCH_DEVICE;
    }

    KeAcquireSpinLock(&unit->StateLock, &oldIrql);
    if (!unit->Req.InFlight || unit->Req.RequestId != resp->RequestId) {
        KeReleaseSpinLock(&unit->StateLock, oldIrql);
        return STATUS_INVALID_PARAMETER;
    }

    unit->Req.TransportStatus = resp->TransportStatus;
    unit->Req.ScsiStatus      = resp->ScsiStatus;
    unit->Req.SenseLength     = (resp->SenseLength <= LANDISC_MAX_SENSE) ? resp->SenseLength : LANDISC_MAX_SENSE;
    if (unit->Req.SenseLength > 0) {
        RtlCopyMemory(unit->Req.SenseData, resp->SenseData, unit->Req.SenseLength);
    }

    if (unit->Req.DataDirection == LANDISC_DIR_IN && resp->DataLength > 0 && unit->Req.DataBuffer != NULL) {
        ULONG copyLen = resp->DataLength;
        if (copyLen > unit->Req.ExpectedDataLen) {
            copyLen = unit->Req.ExpectedDataLen;
        }
        RtlCopyMemory(unit->Req.DataBuffer, (PUCHAR)(resp + 1), copyLen);
        unit->Req.ActualDataLen = copyLen;
    } else {
        unit->Req.ActualDataLen = 0;
    }

    unit->Req.InFlight  = FALSE;
    unit->Req.Completed = TRUE;
    KeSetEvent(&unit->ReqDoneEvent, IO_NO_INCREMENT, FALSE);
    KeReleaseSpinLock(&unit->StateLock, oldIrql);

    Irp->IoStatus.Information = 0;
    return STATUS_SUCCESS;
}

static NTSTATUS LanDiscControlIoctl(PLD_CTL_EXT ctl, PIRP Irp, PIO_STACK_LOCATION irpSp) {
    ULONG code = irpSp->Parameters.DeviceIoControl.IoControlCode;

    switch (code) {
    case IOCTL_LANDISC_ATTACH_UNIT:
        return LanDiscAttachUnit(ctl, Irp, irpSp);

    case IOCTL_LANDISC_DETACH_UNIT: {
        LANDISC_UNIT_SELECT *sel;
        if (irpSp->Parameters.DeviceIoControl.InputBufferLength < sizeof(LANDISC_UNIT_SELECT)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        sel = (LANDISC_UNIT_SELECT *)Irp->AssociatedIrp.SystemBuffer;
        return LanDiscDetachUnitByIndex(ctl, sel->UnitIndex);
    }

    case IOCTL_LANDISC_FETCH_REQUEST:
        return LanDiscFetchRequest(ctl, Irp, irpSp);

    case IOCTL_LANDISC_COMPLETE_REQUEST:
        return LanDiscCompleteRequest(ctl, Irp, irpSp);

    case IOCTL_LANDISC_NOTIFY_MEDIA_CHANGE: {
        LANDISC_UNIT_SELECT *sel;
        PLD_UNIT_EXT unit;
        UCHAR cdb[LANDISC_MAX_CDB];
        UCHAR cdbLen = 0;
        ULONG attempt;
        LARGE_INTEGER delay;

        if (irpSp->Parameters.DeviceIoControl.InputBufferLength < sizeof(LANDISC_UNIT_SELECT)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        sel = (LANDISC_UNIT_SELECT *)Irp->AssociatedIrp.SystemBuffer;
        if (sel->UnitIndex >= LANDISC_MAX_UNITS) {
            return STATUS_INVALID_PARAMETER;
        }
        unit = ctl->Units[sel->UnitIndex];
        if (unit == NULL) {
            return STATUS_NO_SUCH_DEVICE;
        }

        /*
         * Wait out any brief simulated tray-open gap (02/3A/00) and consume
         * pending Unit Attention (06/28/00) so the drive is immediately ready
         * for CDFS volume verification on the very next dir/vol access.
         */
        ld_cdb_test_unit_ready(cdb, &cdbLen);
        delay.QuadPart = -2500000LL; /* 250 ms relative */
        for (attempt = 0; attempt < 16 && !unit->Detaching; attempt++) {
            NTSTATUS st = LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_NONE, NULL, 0, NULL);
            if (NT_SUCCESS(st)) {
                break;
            }
            if (st == (NTSTATUS)LD_NTSTATUS_VERIFY_REQUIRED ||
                st == (NTSTATUS)LD_NTSTATUS_MEDIA_CHANGED) {
                /* Unit attention consumed; re-probe immediately to confirm ready */
                continue;
            }
            if (st == (NTSTATUS)LD_NTSTATUS_NO_MEDIA_IN_DEVICE ||
                st == (NTSTATUS)LD_NTSTATUS_DEVICE_NOT_READY) {
                KeDelayExecutionThread(KernelMode, FALSE, &delay);
                continue;
            }
            break;
        }

        InterlockedIncrement((PLONG)&unit->MediaChangeCount);
        if (unit->DeviceObject->Vpb && (unit->DeviceObject->Vpb->Flags & VPB_MOUNTED)) {
            unit->DeviceObject->Flags |= DO_VERIFY_VOLUME;
        }
        return STATUS_SUCCESS;
    }

    case IOCTL_LANDISC_QUERY_UNITS: {
        LANDISC_QUERY_UNITS_OUT *out;
        ULONG count = 0;
        if (irpSp->Parameters.DeviceIoControl.OutputBufferLength < sizeof(LANDISC_QUERY_UNITS_OUT)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        out = (LANDISC_QUERY_UNITS_OUT *)Irp->AssociatedIrp.SystemBuffer;
        RtlZeroMemory(out, sizeof(LANDISC_QUERY_UNITS_OUT));
        KeWaitForSingleObject(&ctl->UnitsMutex, Executive, KernelMode, FALSE, NULL);
        for (ULONG i = 0; i < LANDISC_MAX_UNITS; i++) {
            if (ctl->Units[i] != NULL) {
                out->Units[i].Active           = ctl->Units[i]->Active ? 1u : 0u;
                out->Units[i].MediaChangeCount = ctl->Units[i]->MediaChangeCount;
                out->Units[i].DriveLetter      = ctl->Units[i]->DriveLetter;
                count++;
            }
        }
        out->UnitCount = count;
        KeReleaseMutex(&ctl->UnitsMutex, FALSE);
        Irp->IoStatus.Information = sizeof(LANDISC_QUERY_UNITS_OUT);
        return STATUS_SUCCESS;
    }

    case IOCTL_LANDISC_READ_TRACE: {
        LANDISC_TRACE_OUT *out;
        KIRQL oldIrql;
        ULONG total, count, start, i;
        if (irpSp->Parameters.DeviceIoControl.OutputBufferLength < sizeof(LANDISC_TRACE_OUT)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        out = (LANDISC_TRACE_OUT *)Irp->AssociatedIrp.SystemBuffer;
        KeAcquireSpinLock(&ctl->TraceLock, &oldIrql);
        total = ctl->TraceSeq;
        count = (total < LANDISC_TRACE_CAP) ? total : LANDISC_TRACE_CAP;
        start = (total < LANDISC_TRACE_CAP) ? 0u : (total - LANDISC_TRACE_CAP);
        out->Total = total;
        out->Count = count;
        for (i = 0; i < count; i++) {
            out->Entries[i] = ctl->Trace[(start + i) % LANDISC_TRACE_CAP];
        }
        KeReleaseSpinLock(&ctl->TraceLock, oldIrql);
        Irp->IoStatus.Information = sizeof(LANDISC_TRACE_OUT);
        return STATUS_SUCCESS;
    }

    default:
        return STATUS_INVALID_DEVICE_REQUEST;
    }
}

/* ---- CD-ROM Unit Read & IOCTLs ---- */

static NTSTATUS NTAPI LanDiscRead(PDEVICE_OBJECT DeviceObject, PIRP Irp) {
    PLD_UNIT_EXT unit = (PLD_UNIT_EXT)DeviceObject->DeviceExtension;
    PIO_STACK_LOCATION irpSp = IoGetCurrentIrpStackLocation(Irp);
    ULONG totalLen;
    LONGLONG byteOffset;
    PUCHAR dst;
    ULONG done = 0;
    NTSTATUS status = STATUS_SUCCESS;

    if (unit->DevType != LD_DEV_CDROM) {
        Irp->IoStatus.Status = STATUS_INVALID_DEVICE_REQUEST;
        Irp->IoStatus.Information = 0;
        IoCompleteRequest(Irp, IO_NO_INCREMENT);
        return STATUS_INVALID_DEVICE_REQUEST;
    }

    totalLen   = irpSp->Parameters.Read.Length;
    byteOffset = irpSp->Parameters.Read.ByteOffset.QuadPart;

    if (totalLen == 0) {
        Irp->IoStatus.Status = STATUS_SUCCESS;
        Irp->IoStatus.Information = 0;
        IoCompleteRequest(Irp, IO_NO_INCREMENT);
        return STATUS_SUCCESS;
    }

    if ((byteOffset % LANDISC_SECTOR_SIZE) != 0 || (totalLen % LANDISC_SECTOR_SIZE) != 0) {
        Irp->IoStatus.Status = STATUS_INVALID_PARAMETER;
        Irp->IoStatus.Information = 0;
        IoCompleteRequest(Irp, IO_NO_INCREMENT);
        return STATUS_INVALID_PARAMETER;
    }

    if (Irp->MdlAddress == NULL) {
        Irp->IoStatus.Status = STATUS_INVALID_PARAMETER;
        Irp->IoStatus.Information = 0;
        IoCompleteRequest(Irp, IO_NO_INCREMENT);
        return STATUS_INVALID_PARAMETER;
    }

    /* MmGetSystemAddressForMdl works on NT 4.0, 2000, and XP */
    dst = (PUCHAR)MmGetSystemAddressForMdl(Irp->MdlAddress);
    if (dst == NULL) {
        Irp->IoStatus.Status = STATUS_INSUFFICIENT_RESOURCES;
        Irp->IoStatus.Information = 0;
        IoCompleteRequest(Irp, IO_NO_INCREMENT);
        return STATUS_INSUFFICIENT_RESOURCES;
    }

    while (done < totalLen) {
        ULONG chunk = totalLen - done;
        ULONG maxChunk = (LANDISC_MAX_DATA / LANDISC_SECTOR_SIZE) * LANDISC_SECTOR_SIZE;
        ULONG lba;
        USHORT blocks;
        UCHAR cdb[LANDISC_MAX_CDB];
        UCHAR cdbLen = 0;
        ULONG actual = 0;

        if (chunk > maxChunk) chunk = maxChunk;
        lba    = (ULONG)((byteOffset + done) / LANDISC_SECTOR_SIZE);
        blocks = (USHORT)(chunk / LANDISC_SECTOR_SIZE);

        ld_cdb_read10(cdb, &cdbLen, lba, blocks);
        status = LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_IN, dst + done, chunk, &actual);
        if (!NT_SUCCESS(status)) {
            break;
        }
        done += actual;
        if (actual < chunk) {
            break;
        }
    }

    LanDiscTraceRecord(IRP_MJ_READ, irpSp->MinorFunction, 0, (UCHAR)unit->UnitIndex,
                       0, totalLen, (ULONG)byteOffset, status);
    Irp->IoStatus.Status = status;
    Irp->IoStatus.Information = NT_SUCCESS(status) ? done : 0;
    IoCompleteRequest(Irp, IO_NO_INCREMENT);
    return status;
}

static NTSTATUS LanDiscCdRomQueryCapacity(PLD_UNIT_EXT unit, ULONG *outBlocks, ULONG *outSectorSize) {
    UCHAR cdb[LANDISC_MAX_CDB];
    UCHAR cdbLen = 0;
    UCHAR capBuf[8];
    ULONG actual = 0;
    NTSTATUS status;

    ld_cdb_read_capacity(cdb, &cdbLen);
    status = LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_IN, capBuf, sizeof(capBuf), &actual);
    if (!NT_SUCCESS(status)) {
        return status;
    }
    if (actual < 8) {
        return STATUS_IO_DEVICE_ERROR;
    }

    *outBlocks     = ld_be32(&capBuf[0]) + 1u;
    *outSectorSize = ld_be32(&capBuf[4]);
    if (*outSectorSize == 0) *outSectorSize = LANDISC_SECTOR_SIZE;
    return STATUS_SUCCESS;
}

static NTSTATUS LanDiscCdRomIoctl(PLD_UNIT_EXT unit, PIRP Irp, PIO_STACK_LOCATION irpSp) {
    ULONG code   = irpSp->Parameters.DeviceIoControl.IoControlCode;
    ULONG inLen  = irpSp->Parameters.DeviceIoControl.InputBufferLength;
    ULONG outLen = irpSp->Parameters.DeviceIoControl.OutputBufferLength;
    PVOID sysBuf = Irp->AssociatedIrp.SystemBuffer;
    UCHAR cdb[LANDISC_MAX_CDB];
    UCHAR cdbLen = 0;
    ULONG actual = 0;
    NTSTATUS status;

    switch (code) {
    case IOCTL_CDROM_CHECK_VERIFY:
    case IOCTL_DISK_CHECK_VERIFY:
    case IOCTL_STORAGE_CHECK_VERIFY:
    case IOCTL_STORAGE_CHECK_VERIFY2: {
        ld_cdb_test_unit_ready(cdb, &cdbLen);
        status = LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_NONE, NULL, 0, NULL);
        if (NT_SUCCESS(status) && outLen >= sizeof(ULONG) && sysBuf != NULL) {
            *(PULONG)sysBuf = unit->MediaChangeCount;
            Irp->IoStatus.Information = sizeof(ULONG);
        }
        return status;
    }

    case IOCTL_CDROM_GET_DRIVE_GEOMETRY:
    case IOCTL_DISK_GET_DRIVE_GEOMETRY: {
        ULONG blocks = 0, secSize = LANDISC_SECTOR_SIZE;
        PDISK_GEOMETRY geom;
        if (outLen < sizeof(DISK_GEOMETRY)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        status = LanDiscCdRomQueryCapacity(unit, &blocks, &secSize);
        if (!NT_SUCCESS(status)) {
            return status;
        }
        geom = (PDISK_GEOMETRY)sysBuf;
        RtlZeroMemory(geom, sizeof(DISK_GEOMETRY));
        geom->MediaType         = RemovableMedia;
        geom->BytesPerSector    = secSize;
        geom->SectorsPerTrack   = 32;
        geom->TracksPerCylinder = 64;
        geom->Cylinders.QuadPart = (LONGLONG)((blocks + (32u * 64u - 1u)) / (32u * 64u));
        Irp->IoStatus.Information = sizeof(DISK_GEOMETRY);
        return STATUS_SUCCESS;
    }

    case IOCTL_CDROM_GET_DRIVE_GEOMETRY_EX:
    case IOCTL_DISK_GET_DRIVE_GEOMETRY_EX: {
        ULONG blocks = 0, secSize = LANDISC_SECTOR_SIZE;
        PDISK_GEOMETRY_EX geomEx;
        ULONG minSize = (ULONG)(FIELD_OFFSET(DISK_GEOMETRY_EX, Data));
        if (outLen < minSize) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        status = LanDiscCdRomQueryCapacity(unit, &blocks, &secSize);
        if (!NT_SUCCESS(status)) {
            return status;
        }
        geomEx = (PDISK_GEOMETRY_EX)sysBuf;
        RtlZeroMemory(geomEx, (outLen < sizeof(DISK_GEOMETRY_EX)) ? outLen : sizeof(DISK_GEOMETRY_EX));
        geomEx->Geometry.MediaType         = RemovableMedia;
        geomEx->Geometry.BytesPerSector    = secSize;
        geomEx->Geometry.SectorsPerTrack   = 32;
        geomEx->Geometry.TracksPerCylinder = 64;
        geomEx->Geometry.Cylinders.QuadPart = (LONGLONG)((blocks + (32u * 64u - 1u)) / (32u * 64u));
        geomEx->DiskSize.QuadPart          = (LONGLONG)blocks * (LONGLONG)secSize;
        Irp->IoStatus.Information = (outLen < sizeof(DISK_GEOMETRY_EX)) ? minSize : sizeof(DISK_GEOMETRY_EX);
        return STATUS_SUCCESS;
    }

    case IOCTL_DISK_GET_LENGTH_INFO: {
        ULONG blocks = 0, secSize = LANDISC_SECTOR_SIZE;
        LD_GET_LENGTH_INFORMATION *lenInfo;
        if (outLen < sizeof(LD_GET_LENGTH_INFORMATION)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        status = LanDiscCdRomQueryCapacity(unit, &blocks, &secSize);
        if (!NT_SUCCESS(status)) {
            return status;
        }
        lenInfo = (LD_GET_LENGTH_INFORMATION *)sysBuf;
        lenInfo->Length.QuadPart = (LONGLONG)blocks * (LONGLONG)secSize;
        Irp->IoStatus.Information = sizeof(LD_GET_LENGTH_INFORMATION);
        return STATUS_SUCCESS;
    }

    case IOCTL_DISK_IS_WRITABLE:
        return STATUS_MEDIA_WRITE_PROTECTED;

    case IOCTL_CDROM_READ_TOC: {
        ULONG allocLen = (outLen > sizeof(CDROM_TOC)) ? sizeof(CDROM_TOC) : outLen;
        if (allocLen < 4) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        ld_cdb_read_toc(cdb, &cdbLen, 1, 0, 0, (USHORT)allocLen);
        status = LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_IN, sysBuf, allocLen, &actual);
        if (NT_SUCCESS(status)) {
            Irp->IoStatus.Information = actual;
        }
        return status;
    }

    case IOCTL_CDROM_READ_TOC_EX: {
        PCDROM_READ_TOC_EX req;
        ULONG allocLen = (outLen > 0xFFFFu) ? 0xFFFFu : outLen;
        if (inLen < sizeof(CDROM_READ_TOC_EX) || allocLen < 4) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        req = (PCDROM_READ_TOC_EX)sysBuf;
        ld_cdb_read_toc(cdb, &cdbLen, req->Msf, req->Format, req->SessionTrack, (USHORT)allocLen);
        status = LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_IN, sysBuf, allocLen, &actual);
        if (NT_SUCCESS(status)) {
            Irp->IoStatus.Information = actual;
        }
        return status;
    }

    case IOCTL_CDROM_GET_LAST_SESSION: {
        ULONG allocLen = (outLen > sizeof(CDROM_TOC_SESSION_DATA)) ? sizeof(CDROM_TOC_SESSION_DATA) : outLen;
        if (allocLen < 4) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        ld_cdb_read_toc(cdb, &cdbLen, 1, 1, 0, (USHORT)allocLen);
        status = LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_IN, sysBuf, allocLen, &actual);
        if (NT_SUCCESS(status)) {
            Irp->IoStatus.Information = actual;
        }
        return status;
    }

    case IOCTL_CDROM_RAW_READ: {
        PRAW_READ_INFO rawReq;
        ULONG lba, secBytes = 0, needBytes;
        PUCHAR dst;

        if (inLen < sizeof(RAW_READ_INFO) || Irp->MdlAddress == NULL) {
            return STATUS_INVALID_PARAMETER;
        }
        rawReq = (PRAW_READ_INFO)sysBuf;
        lba    = (ULONG)(rawReq->DiskOffset.QuadPart / LANDISC_SECTOR_SIZE);
        if (ld_cdb_read_cd(cdb, &cdbLen, lba, rawReq->SectorCount, (ULONG)rawReq->TrackMode, &secBytes) != 0) {
            return STATUS_INVALID_PARAMETER;
        }
        needBytes = rawReq->SectorCount * secBytes;
        if (needBytes == 0 || needBytes > outLen || needBytes > LANDISC_MAX_DATA) {
            return STATUS_INVALID_PARAMETER;
        }
        dst = (PUCHAR)MmGetSystemAddressForMdl(Irp->MdlAddress);
        if (dst == NULL) {
            return STATUS_INSUFFICIENT_RESOURCES;
        }
        status = LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_IN, dst, needBytes, &actual);
        if (NT_SUCCESS(status)) {
            Irp->IoStatus.Information = actual;
        }
        return status;
    }

    case IOCTL_CDROM_READ_Q_CHANNEL: {
        PCDROM_SUB_Q_DATA_FORMAT subReq;
        ULONG allocLen = (outLen > sizeof(SUB_Q_CHANNEL_DATA)) ? sizeof(SUB_Q_CHANNEL_DATA) : outLen;
        if (inLen < sizeof(CDROM_SUB_Q_DATA_FORMAT) || allocLen < 4) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        subReq = (PCDROM_SUB_Q_DATA_FORMAT)sysBuf;
        ld_cdb_read_subchannel(cdb, &cdbLen, 1, 1, subReq->Format, subReq->Track, (USHORT)allocLen);
        status = LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_IN, sysBuf, allocLen, &actual);
        if (NT_SUCCESS(status)) {
            Irp->IoStatus.Information = actual;
        }
        return status;
    }

    case IOCTL_CDROM_EJECT_MEDIA:
    case IOCTL_DISK_EJECT_MEDIA:
    case IOCTL_STORAGE_EJECT_MEDIA: {
        ld_cdb_start_stop(cdb, &cdbLen, 1, 0);
        return LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_NONE, NULL, 0, NULL);
    }

    case IOCTL_CDROM_MEDIA_REMOVAL:
    case IOCTL_DISK_MEDIA_REMOVAL:
    case IOCTL_STORAGE_MEDIA_REMOVAL: {
        PPREVENT_MEDIA_REMOVAL pmr;
        if (inLen < sizeof(PREVENT_MEDIA_REMOVAL)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        pmr = (PPREVENT_MEDIA_REMOVAL)sysBuf;
        ld_cdb_prevent_allow(cdb, &cdbLen, pmr->PreventMediaRemoval ? 1 : 0);
        return LanDiscExecScsi(unit, cdb, cdbLen, LANDISC_DIR_NONE, NULL, 0, NULL);
    }

    case IOCTL_SCSI_GET_CAPABILITIES: {
        PIO_SCSI_CAPABILITIES caps;
        if (outLen < sizeof(IO_SCSI_CAPABILITIES)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        caps = (PIO_SCSI_CAPABILITIES)sysBuf;
        RtlZeroMemory(caps, sizeof(IO_SCSI_CAPABILITIES));
        caps->Length                = sizeof(IO_SCSI_CAPABILITIES);
        caps->MaximumTransferLength = LANDISC_MAX_DATA;
        caps->MaximumPhysicalPages  = (LANDISC_MAX_DATA / PAGE_SIZE) + 1;
        caps->AlignmentMask         = 0;
        caps->TaggedQueuing         = FALSE;
        caps->AdapterScansDown      = FALSE;
        caps->AdapterUsesPio        = FALSE;
        Irp->IoStatus.Information   = sizeof(IO_SCSI_CAPABILITIES);
        return STATUS_SUCCESS;
    }

    case IOCTL_STORAGE_GET_DEVICE_NUMBER: {
        PSTORAGE_DEVICE_NUMBER devNum;
        if (outLen < sizeof(STORAGE_DEVICE_NUMBER)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        devNum = (PSTORAGE_DEVICE_NUMBER)sysBuf;
        devNum->DeviceType      = FILE_DEVICE_CD_ROM;
        devNum->DeviceNumber    = unit->UnitIndex;
        devNum->PartitionNumber = 0xFFFFFFFFu;
        Irp->IoStatus.Information = sizeof(STORAGE_DEVICE_NUMBER);
        return STATUS_SUCCESS;
    }

    case IOCTL_SCSI_GET_ADDRESS: {
        PSCSI_ADDRESS addr;
        if (outLen < sizeof(SCSI_ADDRESS)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        addr = (PSCSI_ADDRESS)sysBuf;
        addr->Length     = sizeof(SCSI_ADDRESS);
        addr->PortNumber = 0;
        addr->PathId     = 0;
        addr->TargetId   = (UCHAR)unit->UnitIndex;
        addr->Lun        = 0;
        Irp->IoStatus.Information = sizeof(SCSI_ADDRESS);
        return STATUS_SUCCESS;
    }

    case IOCTL_SCSI_PASS_THROUGH: {
        PSCSI_PASS_THROUGH spt;
        ULONG dir = LANDISC_DIR_NONE;
        PVOID dataPtr = NULL;
        UCHAR scsiStatus = 0;
        UCHAR sense[LANDISC_MAX_SENSE];
        UCHAR senseLen = 0;

        if (inLen < sizeof(SCSI_PASS_THROUGH) || outLen < sizeof(SCSI_PASS_THROUGH)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        spt = (PSCSI_PASS_THROUGH)sysBuf;
        if (spt->CdbLength == 0 || spt->CdbLength > LANDISC_MAX_CDB ||
            spt->DataTransferLength > LANDISC_MAX_DATA) {
            return STATUS_INVALID_PARAMETER;
        }

        if (spt->DataIn == SCSI_IOCTL_DATA_IN) {
            dir = LANDISC_DIR_IN;
            if (spt->DataBufferOffset + spt->DataTransferLength > outLen) {
                return STATUS_BUFFER_TOO_SMALL;
            }
            dataPtr = (PUCHAR)sysBuf + spt->DataBufferOffset;
        } else if (spt->DataIn == SCSI_IOCTL_DATA_OUT) {
            dir = LANDISC_DIR_OUT;
            if (spt->DataBufferOffset + spt->DataTransferLength > inLen) {
                return STATUS_BUFFER_TOO_SMALL;
            }
            dataPtr = (PUCHAR)sysBuf + spt->DataBufferOffset;
        }

        status = LanDiscSubmitScsi(unit, spt->Cdb, spt->CdbLength, dir, dataPtr,
                                   spt->DataTransferLength, spt->TimeOutValue,
                                   &scsiStatus, sense, &senseLen, &actual);
        if (!NT_SUCCESS(status)) {
            return status;
        }

        spt->ScsiStatus = scsiStatus;
        if (dir == LANDISC_DIR_IN) {
            spt->DataTransferLength = actual;
        }
        if (senseLen > 0 && spt->SenseInfoLength > 0 &&
            spt->SenseInfoOffset + spt->SenseInfoLength <= outLen) {
            ULONG copySense = (senseLen < spt->SenseInfoLength) ? senseLen : spt->SenseInfoLength;
            RtlCopyMemory((PUCHAR)sysBuf + spt->SenseInfoOffset, sense, copySense);
        }

        {
            ULONG infoLen = sizeof(SCSI_PASS_THROUGH);
            if (spt->SenseInfoLength > 0 && spt->SenseInfoOffset + spt->SenseInfoLength > infoLen) {
                infoLen = spt->SenseInfoOffset + spt->SenseInfoLength;
            }
            if (dir == LANDISC_DIR_IN && spt->DataBufferOffset + actual > infoLen) {
                infoLen = spt->DataBufferOffset + actual;
            }
            if (infoLen > outLen) infoLen = outLen;
            Irp->IoStatus.Information = infoLen;
        }
        return STATUS_SUCCESS;
    }

    case IOCTL_SCSI_PASS_THROUGH_DIRECT: {
        PSCSI_PASS_THROUGH_DIRECT sptd;
        ULONG dir = LANDISC_DIR_NONE;
        PVOID kBuf = NULL;
        UCHAR scsiStatus = 0;
        UCHAR sense[LANDISC_MAX_SENSE];
        UCHAR senseLen = 0;

        if (inLen < sizeof(SCSI_PASS_THROUGH_DIRECT) || outLen < sizeof(SCSI_PASS_THROUGH_DIRECT)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        sptd = (PSCSI_PASS_THROUGH_DIRECT)sysBuf;
        if (sptd->CdbLength == 0 || sptd->CdbLength > LANDISC_MAX_CDB ||
            sptd->DataTransferLength > LANDISC_MAX_DATA) {
            return STATUS_INVALID_PARAMETER;
        }

        if (sptd->DataTransferLength > 0) {
            if (sptd->DataBuffer == NULL) {
                return STATUS_INVALID_PARAMETER;
            }
            kBuf = ExAllocatePoolWithTag(NonPagedPool, sptd->DataTransferLength, LANDISC_POOL_TAG);
            if (kBuf == NULL) {
                return STATUS_INSUFFICIENT_RESOURCES;
            }
            if (sptd->DataIn == SCSI_IOCTL_DATA_OUT) {
                dir = LANDISC_DIR_OUT;
                RtlCopyMemory(kBuf, sptd->DataBuffer, sptd->DataTransferLength);
            } else if (sptd->DataIn == SCSI_IOCTL_DATA_IN) {
                dir = LANDISC_DIR_IN;
            }
        }

        status = LanDiscSubmitScsi(unit, sptd->Cdb, sptd->CdbLength, dir, kBuf,
                                   sptd->DataTransferLength, sptd->TimeOutValue,
                                   &scsiStatus, sense, &senseLen, &actual);
        if (NT_SUCCESS(status)) {
            if (dir == LANDISC_DIR_IN && actual > 0 && kBuf != NULL) {
                RtlCopyMemory(sptd->DataBuffer, kBuf, actual);
                sptd->DataTransferLength = actual;
            }
            sptd->ScsiStatus = scsiStatus;
            if (senseLen > 0 && sptd->SenseInfoLength > 0 &&
                sptd->SenseInfoOffset + sptd->SenseInfoLength <= outLen) {
                ULONG copySense = (senseLen < sptd->SenseInfoLength) ? senseLen : sptd->SenseInfoLength;
                RtlCopyMemory((PUCHAR)sysBuf + sptd->SenseInfoOffset, sense, copySense);
            }
            {
                ULONG infoLen = sizeof(SCSI_PASS_THROUGH_DIRECT);
                if (sptd->SenseInfoLength > 0 && sptd->SenseInfoOffset + sptd->SenseInfoLength > infoLen) {
                    infoLen = sptd->SenseInfoOffset + sptd->SenseInfoLength;
                }
                if (infoLen > outLen) infoLen = outLen;
                Irp->IoStatus.Information = infoLen;
            }
        }

        if (kBuf != NULL) {
            ExFreePoolWithTag(kBuf, LANDISC_POOL_TAG);
        }
        return status;
    }

    case IOCTL_STORAGE_QUERY_PROPERTY: {
        PSTORAGE_PROPERTY_QUERY q;
        if (inLen < sizeof(STORAGE_PROPERTY_QUERY) || outLen < sizeof(STORAGE_DESCRIPTOR_HEADER)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        q = (PSTORAGE_PROPERTY_QUERY)sysBuf;
        if (q->PropertyId == StorageDeviceProperty) {
            static const char vendorStr[]  = "CraZyP";
            static const char productStr[] = "LanDisc CD-ROM";
            static const char revStr[]     = "1.0";
            ULONG totalSize = sizeof(STORAGE_DEVICE_DESCRIPTOR) +
                              sizeof(vendorStr) + sizeof(productStr) + sizeof(revStr);

            if (outLen < sizeof(STORAGE_DEVICE_DESCRIPTOR)) {
                PSTORAGE_DESCRIPTOR_HEADER hdr = (PSTORAGE_DESCRIPTOR_HEADER)sysBuf;
                hdr->Version = sizeof(STORAGE_DEVICE_DESCRIPTOR);
                hdr->Size    = totalSize;
                Irp->IoStatus.Information = sizeof(STORAGE_DESCRIPTOR_HEADER);
                return STATUS_SUCCESS;
            }
            {
                PSTORAGE_DEVICE_DESCRIPTOR desc = (PSTORAGE_DEVICE_DESCRIPTOR)sysBuf;
                ULONG off = sizeof(STORAGE_DEVICE_DESCRIPTOR);
                RtlZeroMemory(desc, (outLen < totalSize) ? outLen : totalSize);
                desc->Version        = sizeof(STORAGE_DEVICE_DESCRIPTOR);
                desc->Size           = totalSize;
                desc->DeviceType     = 0x05; /* READ_ONLY_DIRECT_ACCESS_DEVICE (CD-ROM) */
                desc->RemovableMedia = TRUE;
                desc->BusType        = BusTypeScsi;

                if (outLen >= totalSize) {
                    desc->VendorIdOffset = off;
                    RtlCopyMemory((PUCHAR)desc + off, vendorStr, sizeof(vendorStr));
                    off += sizeof(vendorStr);
                    desc->ProductIdOffset = off;
                    RtlCopyMemory((PUCHAR)desc + off, productStr, sizeof(productStr));
                    off += sizeof(productStr);
                    desc->ProductRevisionOffset = off;
                    RtlCopyMemory((PUCHAR)desc + off, revStr, sizeof(revStr));
                    Irp->IoStatus.Information = totalSize;
                } else {
                    Irp->IoStatus.Information = sizeof(STORAGE_DEVICE_DESCRIPTOR);
                }
            }
            return STATUS_SUCCESS;
        }
        if (q->PropertyId == StorageAdapterProperty) {
            if (outLen < sizeof(STORAGE_ADAPTER_DESCRIPTOR)) {
                PSTORAGE_DESCRIPTOR_HEADER hdr = (PSTORAGE_DESCRIPTOR_HEADER)sysBuf;
                hdr->Version = sizeof(STORAGE_ADAPTER_DESCRIPTOR);
                hdr->Size    = sizeof(STORAGE_ADAPTER_DESCRIPTOR);
                Irp->IoStatus.Information = sizeof(STORAGE_DESCRIPTOR_HEADER);
                return STATUS_SUCCESS;
            }
            {
                PSTORAGE_ADAPTER_DESCRIPTOR ad = (PSTORAGE_ADAPTER_DESCRIPTOR)sysBuf;
                RtlZeroMemory(ad, sizeof(STORAGE_ADAPTER_DESCRIPTOR));
                ad->Version               = sizeof(STORAGE_ADAPTER_DESCRIPTOR);
                ad->Size                  = sizeof(STORAGE_ADAPTER_DESCRIPTOR);
                ad->MaximumTransferLength = LANDISC_MAX_DATA;
                ad->MaximumPhysicalPages  = (LANDISC_MAX_DATA / PAGE_SIZE) + 1;
                ad->BusType               = BusTypeScsi;
                Irp->IoStatus.Information = sizeof(STORAGE_ADAPTER_DESCRIPTOR);
            }
            return STATUS_SUCCESS;
        }
        return STATUS_INVALID_DEVICE_REQUEST;
    }

    case IOCTL_MOUNTDEV_QUERY_DEVICE_NAME: {
        PMOUNTDEV_NAME nameOut;
        ULONG need = (ULONG)(FIELD_OFFSET(MOUNTDEV_NAME, Name) + unit->DeviceName.Length);
        if (outLen < sizeof(MOUNTDEV_NAME)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        nameOut = (PMOUNTDEV_NAME)sysBuf;
        nameOut->NameLength = unit->DeviceName.Length;
        if (outLen < need) {
            Irp->IoStatus.Information = sizeof(MOUNTDEV_NAME);
            return STATUS_BUFFER_OVERFLOW;
        }
        RtlCopyMemory(nameOut->Name, unit->DeviceName.Buffer, unit->DeviceName.Length);
        Irp->IoStatus.Information = need;
        return STATUS_SUCCESS;
    }

    case IOCTL_MOUNTDEV_QUERY_UNIQUE_ID: {
        PMOUNTDEV_UNIQUE_ID idOut;
        ULONG need = (ULONG)(FIELD_OFFSET(MOUNTDEV_UNIQUE_ID, UniqueId) + unit->DeviceName.Length);
        if (outLen < sizeof(MOUNTDEV_UNIQUE_ID)) {
            return STATUS_BUFFER_TOO_SMALL;
        }
        idOut = (PMOUNTDEV_UNIQUE_ID)sysBuf;
        idOut->UniqueIdLength = unit->DeviceName.Length;
        if (outLen < need) {
            Irp->IoStatus.Information = sizeof(MOUNTDEV_UNIQUE_ID);
            return STATUS_BUFFER_OVERFLOW;
        }
        RtlCopyMemory(idOut->UniqueId, unit->DeviceName.Buffer, unit->DeviceName.Length);
        Irp->IoStatus.Information = need;
        return STATUS_SUCCESS;
    }

    default:
        return STATUS_INVALID_DEVICE_REQUEST;
    }
}

/* ---- Dispatch & Driver Lifecycle ---- */

static NTSTATUS NTAPI LanDiscCreateClose(PDEVICE_OBJECT DeviceObject, PIRP Irp) {
    LD_DEV_TYPE *devType = (LD_DEV_TYPE *)DeviceObject->DeviceExtension;
    if (*devType == LD_DEV_CDROM) {
        PIO_STACK_LOCATION irpSp = IoGetCurrentIrpStackLocation(Irp);
        PLD_UNIT_EXT unit = (PLD_UNIT_EXT)DeviceObject->DeviceExtension;
        LanDiscTraceRecord(irpSp->MajorFunction, irpSp->MinorFunction, 0, (UCHAR)unit->UnitIndex,
                           0, 0, 0, STATUS_SUCCESS);
    }
    Irp->IoStatus.Status = STATUS_SUCCESS;
    Irp->IoStatus.Information = 0;
    IoCompleteRequest(Irp, IO_NO_INCREMENT);
    return STATUS_SUCCESS;
}

static NTSTATUS NTAPI LanDiscUnhandledMajor(PDEVICE_OBJECT DeviceObject, PIRP Irp) {
    LD_DEV_TYPE *devType = (LD_DEV_TYPE *)DeviceObject->DeviceExtension;
    PIO_STACK_LOCATION irpSp = IoGetCurrentIrpStackLocation(Irp);
    if (*devType == LD_DEV_CDROM) {
        PLD_UNIT_EXT unit = (PLD_UNIT_EXT)DeviceObject->DeviceExtension;
        LanDiscTraceRecord(irpSp->MajorFunction, irpSp->MinorFunction, 0, (UCHAR)unit->UnitIndex,
                           irpSp->Parameters.DeviceIoControl.IoControlCode,
                           irpSp->Parameters.DeviceIoControl.InputBufferLength,
                           irpSp->Parameters.DeviceIoControl.OutputBufferLength,
                           STATUS_INVALID_DEVICE_REQUEST);
    }
    Irp->IoStatus.Status = STATUS_INVALID_DEVICE_REQUEST;
    Irp->IoStatus.Information = 0;
    IoCompleteRequest(Irp, IO_NO_INCREMENT);
    return STATUS_INVALID_DEVICE_REQUEST;
}

static NTSTATUS NTAPI LanDiscDeviceControl(PDEVICE_OBJECT DeviceObject, PIRP Irp) {
    PIO_STACK_LOCATION irpSp = IoGetCurrentIrpStackLocation(Irp);
    LD_DEV_TYPE *devType = (LD_DEV_TYPE *)DeviceObject->DeviceExtension;
    NTSTATUS status;

    Irp->IoStatus.Information = 0;
    if (*devType == LD_DEV_CONTROL) {
        status = LanDiscControlIoctl((PLD_CTL_EXT)DeviceObject->DeviceExtension, Irp, irpSp);
    } else if (*devType == LD_DEV_CDROM) {
        PLD_UNIT_EXT unit = (PLD_UNIT_EXT)DeviceObject->DeviceExtension;
        status = LanDiscCdRomIoctl(unit, Irp, irpSp);
        LanDiscTraceRecord(irpSp->MajorFunction, irpSp->MinorFunction, 0, (UCHAR)unit->UnitIndex,
                           irpSp->Parameters.DeviceIoControl.IoControlCode,
                           irpSp->Parameters.DeviceIoControl.InputBufferLength,
                           irpSp->Parameters.DeviceIoControl.OutputBufferLength,
                           status);
    } else {
        status = STATUS_INVALID_DEVICE_REQUEST;
    }

    Irp->IoStatus.Status = status;
    IoCompleteRequest(Irp, IO_NO_INCREMENT);
    return status;
}

static VOID NTAPI LanDiscUnload(PDRIVER_OBJECT DriverObject) {
    UNREFERENCED_PARAMETER(DriverObject);
    if (g_ControlDevice != NULL) {
        PLD_CTL_EXT ctl = (PLD_CTL_EXT)g_ControlDevice->DeviceExtension;
        UNICODE_STRING symLink;

        for (ULONG i = 0; i < LANDISC_MAX_UNITS; i++) {
            if (ctl->Units[i] != NULL) {
                LanDiscDetachUnitByIndex(ctl, i);
            }
        }
        RtlInitUnicodeString(&symLink, LANDISC_CTL_SYMLINK_NT);
        IoDeleteSymbolicLink(&symLink);
        IoDeleteDevice(g_ControlDevice);
        g_ControlDevice = NULL;
    }
}

NTSTATUS NTAPI DriverEntry(PDRIVER_OBJECT DriverObject, PUNICODE_STRING RegistryPath) {
    UNICODE_STRING devName;
    UNICODE_STRING symLink;
    PDEVICE_OBJECT ctlDev = NULL;
    PLD_CTL_EXT ctl;
    NTSTATUS status;

    UNREFERENCED_PARAMETER(RegistryPath);

    RtlInitUnicodeString(&devName, LANDISC_CTL_DEVICE_NT);
    RtlInitUnicodeString(&symLink, LANDISC_CTL_SYMLINK_NT);

    status = IoCreateDevice(
        DriverObject,
        sizeof(LD_CTL_EXT),
        &devName,
        FILE_DEVICE_LANDISC,
        0,
        FALSE,
        &ctlDev
    );
    if (!NT_SUCCESS(status)) {
        return status;
    }

    status = IoCreateSymbolicLink(&symLink, &devName);
    if (!NT_SUCCESS(status)) {
        IoDeleteDevice(ctlDev);
        return status;
    }

    ctl = (PLD_CTL_EXT)ctlDev->DeviceExtension;
    RtlZeroMemory(ctl, sizeof(LD_CTL_EXT));
    ctl->DevType      = LD_DEV_CONTROL;
    ctl->DriverObject = DriverObject;
    KeInitializeMutex(&ctl->UnitsMutex, 0);
    KeInitializeSpinLock(&ctl->TraceLock);

    ctlDev->Flags |= DO_BUFFERED_IO;
    ctlDev->Flags &= ~DO_DEVICE_INITIALIZING;
    g_ControlDevice = ctlDev;

    {
        ULONG mj;
        for (mj = 0; mj <= IRP_MJ_MAXIMUM_FUNCTION; mj++) {
            DriverObject->MajorFunction[mj] = LanDiscUnhandledMajor;
        }
    }
    DriverObject->DriverUnload                         = LanDiscUnload;
    DriverObject->MajorFunction[IRP_MJ_CREATE]         = LanDiscCreateClose;
    DriverObject->MajorFunction[IRP_MJ_CLOSE]          = LanDiscCreateClose;
    DriverObject->MajorFunction[IRP_MJ_CLEANUP]        = LanDiscCreateClose;
    DriverObject->MajorFunction[IRP_MJ_READ]           = LanDiscRead;
    DriverObject->MajorFunction[IRP_MJ_DEVICE_CONTROL] = LanDiscDeviceControl;

    return STATUS_SUCCESS;
}
