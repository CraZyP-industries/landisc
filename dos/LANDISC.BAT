@ECHO OFF
REM LANDISC.BAT - swap LanDisc slots from MS-DOS.
REM Assumes the _LANDISC share is mapped to drive Z: (NET USE Z: \\LANDISC\_LANDISC)
REM Usage:
REM   LANDISC                     show the menu
REM   LANDISC LIST                list library images
REM   LANDISC STATUS              show slots
REM   LANDISC LOAD 1 DOOM2.ISO    load an image (path, name or #number)
REM   LANDISC EJECT 1             eject a slot
IF "%1"=="" GOTO MENU
IF /I "%1"=="LIST" GOTO SHOW
IF /I "%1"=="STATUS" GOTO SHOW
IF /I "%1"=="LOAD" GOTO SEND
IF /I "%1"=="EJECT" GOTO SEND
ECHO Unknown command: %1
GOTO END
:SEND
ECHO %1 %2 %3 %4> Z:\COMMAND.TXT
GOTO WAIT
:SHOW
ECHO %1> Z:\COMMAND.TXT
GOTO WAIT
:MENU
TYPE Z:\STATUS.TXT
ECHO.
ECHO Type a command, for example:  LOAD 1 DOOM2.ISO   or   EJECT 2
ECHO Leave blank to quit.
COMMAND /C ECHO.> Z:\INPUT.TMP
COPY Z:\INPUT.TMP + CON > NUL
GOTO END
:WAIT
REM Give LanDisc a moment to run the command, then show the result.
ECHO Command sent. Result:
TYPE Z:\RESULT.TXT
TYPE Z:\STATUS.TXT
:END
