; todo-mcp Windows 安装器（NSIS）。由 release.yml 的 installer 任务调用：
;   makensis -DVERSION=v0.6.0 -DARCH=amd64 \
;            -DSOURCE="$PWD/todo-mcp.exe" -DREADME="$PWD/README.md" -DDOCS="$PWD/docs/mcp.md" \
;            installer/todo-mcp.nsi
; 未签名：SmartScreen 可能提示「未知发布者」，点「更多信息 → 仍要运行」。

!ifndef VERSION
  !define VERSION "v0.0.0"
!endif
!ifndef ARCH
  !define ARCH "amd64"
!endif
!ifndef SOURCE
  !define SOURCE "todo-mcp.exe"
!endif
!ifndef README
  !define README "README.md"
!endif
!ifndef DOCS
  !define DOCS "docs/mcp.md"
!endif

!define APPNAME "todo-mcp"
!define PRODUCT "待办 todo-mcp"
!define PUBLISHER "linCoder96"
!define REGKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APPNAME}"

Name "${PRODUCT} ${VERSION}"
OutFile "todo-mcp-${VERSION}-windows-${ARCH}-setup.exe"
Unicode true
InstallDir "$LOCALAPPDATA\${APPNAME}"
InstallDirRegKey HKCU "Software\${APPNAME}" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma

!include "MUI2.nsh"

!define MUI_ABORTWARNING
; 图标：exe 自身的图标与版本信息由 go-winres 生成的 rsrc_windows_*.syso 内嵌
; （见 main.go 的 go:generate），安装后桌面/开始菜单快捷方式自动继承 exe 图标。
; 安装器本体（setup.exe / uninstall.exe）用 assets/icon.ico（由 icon.png 生成的
; 单帧 256px PNG 压缩 ICO，入库；assets/icon.ico 相对脚本目录，CI/本地一致）。
!define MUI_ICON "..\assets\icon.ico"
!define MUI_UNICON "..\assets\icon.ico"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\${APPNAME}.exe"
!define MUI_FINISHPAGE_RUN_TEXT "启动 ${PRODUCT}"
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "English"

Section "主程序" SEC_MAIN
  SectionIn RO
  SetOutPath "$INSTDIR"
  ; 三个文件路径都由 release.yml 传绝对路径（makensis 的 File 相对路径基准目录
  ; 与脚本所在目录/工作目录相关，CI 上传相对路径找不到文件会 abort）。
  File "${SOURCE}"
  File "${README}"
  File "${DOCS}"

  ; 开始菜单快捷方式
  CreateDirectory "$SMPROGRAMS\${PRODUCT}"
  CreateShortcut "$SMPROGRAMS\${PRODUCT}\${PRODUCT}.lnk" "$INSTDIR\${APPNAME}.exe"
  CreateShortcut "$SMPROGRAMS\${PRODUCT}\卸载.lnk" "$INSTDIR\uninstall.exe"

  ; 桌面快捷方式
  CreateShortcut "$DESKTOP\${PRODUCT}.lnk" "$INSTDIR\${APPNAME}.exe"

  ; 卸载信息（HKCU，无需管理员）
  WriteRegStr HKCU "Software\${APPNAME}" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "${REGKEY}" "DisplayName" "${PRODUCT}"
  WriteRegStr HKCU "${REGKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${REGKEY}" "Publisher" "${PUBLISHER}"
  WriteRegStr HKCU "${REGKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${REGKEY}" "UninstallString" "$INSTDIR\uninstall.exe"
  WriteRegStr HKCU "${REGKEY}" "DisplayIcon" "$INSTDIR\${APPNAME}.exe"
  WriteRegDWORD HKCU "${REGKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${REGKEY}" "NoRepair" 1

  WriteUninstaller "$INSTDIR\uninstall.exe"
SectionEnd

; 卸载代码必须放在名字为 "Uninstall" 的 section（NSIS 内置特殊名，不区分大小写）。
; 写成别的中文名会被当成普通安装 section，安装时立即执行下面的 Delete/RMDir，
; 把刚装进 $INSTDIR 的文件和快捷方式全删掉（v0.9.0 安装目录为空的根因）。
Section "Uninstall"
  Delete "$INSTDIR\${APPNAME}.exe"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\mcp.md"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"

  Delete "$SMPROGRAMS\${PRODUCT}\${PRODUCT}.lnk"
  Delete "$SMPROGRAMS\${PRODUCT}\卸载.lnk"
  RMDir "$SMPROGRAMS\${PRODUCT}"
  Delete "$DESKTOP\${PRODUCT}.lnk"

  DeleteRegKey HKCU "${REGKEY}"
  DeleteRegKey HKCU "Software\${APPNAME}"
SectionEnd
