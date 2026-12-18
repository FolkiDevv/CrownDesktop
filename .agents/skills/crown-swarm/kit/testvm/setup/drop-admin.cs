// drop-admin.exe [--il high|medium] [--grant] [--desktop] [--winsta] -- <command line>
// Запускает команду с урезанной версией собственного токена: группы Administrators (S-1-5-32-544)
// и "Local account and member of Administrators" (S-1-5-114) — deny-only, привилегии сняты
// (DISABLE_MAX_PRIVILEGE). Остальные группы, в том числе Hyper-V Administrators (S-1-5-32-578), остаются.
//   --il medium  понизить уровень целостности до Medium (по умолчанию остаётся исходный);
//   --grant      дать SID пользователя доступ к текущим window station и desktop (и метку Medium),
//                иначе в неинтерактивном сеансе задачи урезанный процесс падает с 0xC0000142;
//   --desktop    запускать на отдельном desktop с открытым DACL в текущей window station;
//   --winsta     запускать на отдельных window station и desktop с открытым DACL (как песочница Chromium).
// Ждёт завершения и возвращает код выхода. Ошибки пишет в stderr.
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Security.Principal;
using System.Text;

static class DropAdmin {
    const uint TOKEN_ALL_ACCESS = 0xF01FF;
    const uint DISABLE_MAX_PRIVILEGE = 0x1;
    const int TokenIntegrityLevel = 25;
    const uint SE_GROUP_INTEGRITY = 0x20;
    const uint INFINITE = 0xFFFFFFFF;
    const uint CREATE_NO_WINDOW = 0x08000000;
    const int SE_WINDOW_OBJECT = 7;
    const uint DACL_SECURITY_INFORMATION = 4, LABEL_SECURITY_INFORMATION = 0x10;
    const uint READ_CONTROL = 0x20000, WRITE_DAC = 0x40000, WRITE_OWNER = 0x80000;
    const uint WINSTA_ALL = 0x37F | 0xF0000, DESKTOP_ALL = 0x1FF | 0xF0000;
    const int UOI_NAME = 2;

    [StructLayout(LayoutKind.Sequential)] struct SID_AND_ATTRIBUTES { public IntPtr Sid; public uint Attributes; }
    [StructLayout(LayoutKind.Sequential)] struct TOKEN_MANDATORY_LABEL { public SID_AND_ATTRIBUTES Label; }
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    struct STARTUPINFO {
        public int cb; public string lpReserved, lpDesktop, lpTitle;
        public int dwX, dwY, dwXSize, dwYSize, dwXCountChars, dwYCountChars, dwFillAttribute, dwFlags;
        public short wShowWindow, cbReserved2; public IntPtr lpReserved2, hStdInput, hStdOutput, hStdError;
    }
    [StructLayout(LayoutKind.Sequential)] struct PROCESS_INFORMATION { public IntPtr hProcess, hThread; public int dwProcessId, dwThreadId; }
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    struct TRUSTEE { public IntPtr pMultipleTrustee; public int MultipleTrusteeOperation, TrusteeForm, TrusteeType; public IntPtr ptstrName; }
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    struct EXPLICIT_ACCESS { public uint grfAccessPermissions; public int grfAccessMode; public uint grfInheritance; public TRUSTEE Trustee; }
    [StructLayout(LayoutKind.Sequential)] struct SECURITY_ATTRIBUTES { public int nLength; public IntPtr lpSecurityDescriptor; public bool bInheritHandle; }

    [DllImport("advapi32.dll", SetLastError = true)] static extern bool OpenProcessToken(IntPtr h, uint access, out IntPtr token);
    [DllImport("kernel32.dll")] static extern IntPtr GetCurrentProcess();
    [DllImport("kernel32.dll")] static extern uint GetCurrentThreadId();
    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)] static extern bool ConvertStringSidToSid(string s, out IntPtr sid);
    [DllImport("advapi32.dll", SetLastError = true)]
    static extern bool CreateRestrictedToken(IntPtr existing, uint flags, uint disableCount, SID_AND_ATTRIBUTES[] disable,
        uint delCount, IntPtr del, uint restrictCount, IntPtr restrict, out IntPtr newToken);
    [DllImport("advapi32.dll", SetLastError = true)] static extern bool SetTokenInformation(IntPtr t, int cls, ref TOKEN_MANDATORY_LABEL info, int len);
    [DllImport("advapi32.dll", SetLastError = true)] static extern bool SetTokenInformation(IntPtr t, int cls, ref IntPtr info, int len);
    [DllImport("advapi32.dll", SetLastError = true)] static extern int GetLengthSid(IntPtr sid);
    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool CreateProcessAsUser(IntPtr token, string app, StringBuilder cmd, IntPtr pa, IntPtr ta, bool inherit, uint flags,
        IntPtr env, string dir, ref STARTUPINFO si, out PROCESS_INFORMATION pi);
    [DllImport("kernel32.dll")] static extern uint WaitForSingleObject(IntPtr h, uint ms);
    [DllImport("kernel32.dll")] static extern bool GetExitCodeProcess(IntPtr h, out uint code);
    [DllImport("user32.dll")] static extern IntPtr GetProcessWindowStation();
    [DllImport("user32.dll")] static extern IntPtr GetThreadDesktop(uint tid);
    [DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool GetUserObjectInformation(IntPtr h, int index, StringBuilder info, int len, out int needed);
    [DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Unicode)] static extern IntPtr OpenWindowStation(string name, bool inherit, uint access);
    [DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Unicode)] static extern IntPtr OpenDesktop(string name, uint flags, bool inherit, uint access);
    [DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern IntPtr CreateWindowStation(string name, uint flags, uint access, ref SECURITY_ATTRIBUTES sa);
    [DllImport("user32.dll", SetLastError = true)] static extern bool SetProcessWindowStation(IntPtr h);
    [DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern IntPtr CreateDesktop(string name, IntPtr dev, IntPtr mode, uint flags, uint access, ref SECURITY_ATTRIBUTES sa);
    [DllImport("advapi32.dll", SetLastError = true)]
    static extern uint GetSecurityInfo(IntPtr h, int type, uint info, IntPtr owner, IntPtr group, out IntPtr dacl, IntPtr sacl, out IntPtr sd);
    [DllImport("advapi32.dll", SetLastError = true)]
    static extern uint SetSecurityInfo(IntPtr h, int type, uint info, IntPtr owner, IntPtr group, IntPtr dacl, IntPtr sacl);
    [DllImport("advapi32.dll", SetLastError = true)]
    static extern uint SetEntriesInAcl(int count, ref EXPLICIT_ACCESS ea, IntPtr oldAcl, out IntPtr newAcl);
    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool ConvertStringSecurityDescriptorToSecurityDescriptor(string s, uint rev, out IntPtr sd, out uint size);
    [DllImport("advapi32.dll", SetLastError = true)]
    static extern bool GetSecurityDescriptorDacl(IntPtr sd, out bool present, out IntPtr dacl, out bool defaulted);
    [DllImport("advapi32.dll", SetLastError = true)]
    static extern bool GetSecurityDescriptorSacl(IntPtr sd, out bool present, out IntPtr sacl, out bool defaulted);

    static IntPtr Sid(string s) { IntPtr p; if (!ConvertStringSidToSid(s, out p)) throw new Win32Exception(); return p; }

    static string ObjName(IntPtr h) {
        var sb = new StringBuilder(256); int n;
        if (!GetUserObjectInformation(h, UOI_NAME, sb, sb.Capacity * 2, out n)) throw new Win32Exception();
        return sb.ToString();
    }

    static void Grant(IntPtr h, IntPtr sid, uint access, string what) {
        IntPtr dacl, sd;
        uint rc = GetSecurityInfo(h, SE_WINDOW_OBJECT, DACL_SECURITY_INFORMATION, IntPtr.Zero, IntPtr.Zero, out dacl, IntPtr.Zero, out sd);
        if (rc != 0) throw new Win32Exception((int)rc, what + ": GetSecurityInfo");
        var ea = new EXPLICIT_ACCESS { grfAccessPermissions = access, grfAccessMode = 1 /*GRANT*/, grfInheritance = 0 };
        ea.Trustee.TrusteeForm = 0; /*TRUSTEE_IS_SID*/ ea.Trustee.TrusteeType = 1; ea.Trustee.ptstrName = sid;
        IntPtr ndacl;
        rc = SetEntriesInAcl(1, ref ea, dacl, out ndacl);
        if (rc != 0) throw new Win32Exception((int)rc, what + ": SetEntriesInAcl");
        rc = SetSecurityInfo(h, SE_WINDOW_OBJECT, DACL_SECURITY_INFORMATION, IntPtr.Zero, IntPtr.Zero, ndacl, IntPtr.Zero);
        if (rc != 0) throw new Win32Exception((int)rc, what + ": SetSecurityInfo DACL");
        IntPtr lsd; uint sz;
        if (ConvertStringSecurityDescriptorToSecurityDescriptor("S:(ML;;NW;;;ME)", 1, out lsd, out sz)) {
            bool p, d; IntPtr sacl;
            if (GetSecurityDescriptorSacl(lsd, out p, out sacl, out d))
                SetSecurityInfo(h, SE_WINDOW_OBJECT, LABEL_SECURITY_INFORMATION, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, sacl); // best effort
        }
    }

    static int Main() {
        try {
            string raw = Environment.CommandLine;
            int sep = raw.IndexOf(" -- ");
            if (sep < 0) { Console.Error.WriteLine("usage: drop-admin.exe [--il high|medium] [--grant] [--desktop] [--winsta] -- <command line>"); return 2; }
            string opts = " " + raw.Substring(0, sep) + " ";
            string cmd = raw.Substring(sep + 4).Trim();
            bool medium = opts.Contains(" --il medium ");
            bool grant = opts.Contains(" --grant ");
            bool newDesk = opts.Contains(" --desktop ");
            bool newWinsta = opts.Contains(" --winsta ");

            IntPtr tok;
            if (!OpenProcessToken(GetCurrentProcess(), TOKEN_ALL_ACCESS, out tok)) throw new Win32Exception();
            var disable = new[] {
                new SID_AND_ATTRIBUTES { Sid = Sid("S-1-5-32-544") },
                new SID_AND_ATTRIBUTES { Sid = Sid("S-1-5-114") },
            };
            IntPtr rtok;
            if (!CreateRestrictedToken(tok, DISABLE_MAX_PRIVILEGE, (uint)disable.Length, disable, 0, IntPtr.Zero, 0, IntPtr.Zero, out rtok))
                throw new Win32Exception();
            // У админского токена владелец по умолчанию и DACL по умолчанию — Administrators. После того как
            // группа стала deny-only, новый процесс не может открыть собственные объекты и падает с 0xC0000142.
            // Поэтому владелец — пользователь, DACL по умолчанию — пользователь и SYSTEM.
            string dacl = opts.Contains(" --sim-admin-dacl ") ? "D:(A;;GA;;;BA)(A;;GA;;;SY)" : "D:(A;;GA;;;" + WindowsIdentity.GetCurrent().User.Value + ")(A;;GA;;;SY)";
            {
                IntPtr dsd; uint dsz; bool dp, dd; IntPtr pdacl;
                if (!ConvertStringSecurityDescriptorToSecurityDescriptor(dacl, 1, out dsd, out dsz)) throw new Win32Exception();
                if (!GetSecurityDescriptorDacl(dsd, out dp, out pdacl, out dd)) throw new Win32Exception();
                if (!SetTokenInformation(rtok, 6 /*TokenDefaultDacl*/, ref pdacl, IntPtr.Size)) throw new Win32Exception(Marshal.GetLastWin32Error(), "TokenDefaultDacl");
                if (!opts.Contains(" --sim-admin-dacl ")) {
                    IntPtr owner = Sid(WindowsIdentity.GetCurrent().User.Value);
                    if (!SetTokenInformation(rtok, 4 /*TokenOwner*/, ref owner, IntPtr.Size)) throw new Win32Exception(Marshal.GetLastWin32Error(), "TokenOwner");
                }
            }
            if (medium) {
                var tml = new TOKEN_MANDATORY_LABEL();
                tml.Label.Sid = Sid("S-1-16-8192");
                tml.Label.Attributes = SE_GROUP_INTEGRITY;
                if (!SetTokenInformation(rtok, TokenIntegrityLevel, ref tml, Marshal.SizeOf(tml) + GetLengthSid(tml.Label.Sid)))
                    throw new Win32Exception();
            }

            string wsName = ObjName(GetProcessWindowStation());
            string deskName = ObjName(GetThreadDesktop(GetCurrentThreadId()));
            IntPtr userSid = Sid(WindowsIdentity.GetCurrent().User.Value);
            IntPtr keepDesk = IntPtr.Zero;
            if (grant) {
                IntPtr ws = OpenWindowStation(wsName, false, READ_CONTROL | WRITE_DAC | WRITE_OWNER);
                if (ws == IntPtr.Zero) throw new Win32Exception(Marshal.GetLastWin32Error(), "OpenWindowStation " + wsName);
                Grant(ws, userSid, WINSTA_ALL, "winsta");
                IntPtr dk = OpenDesktop(deskName, 0, false, READ_CONTROL | WRITE_DAC | WRITE_OWNER);
                if (dk == IntPtr.Zero) throw new Win32Exception(Marshal.GetLastWin32Error(), "OpenDesktop " + deskName);
                Grant(dk, userSid, DESKTOP_ALL, "desktop");
            }
            if (newDesk) {
                IntPtr sd; uint sz;
                if (!ConvertStringSecurityDescriptorToSecurityDescriptor("D:(A;;GA;;;WD)S:(ML;;NW;;;LW)", 1, out sd, out sz)) throw new Win32Exception();
                var sa = new SECURITY_ATTRIBUTES { nLength = Marshal.SizeOf(typeof(SECURITY_ATTRIBUTES)), lpSecurityDescriptor = sd };
                deskName = "crowntvm-" + System.Diagnostics.Process.GetCurrentProcess().Id;
                keepDesk = CreateDesktop(deskName, IntPtr.Zero, IntPtr.Zero, 0, DESKTOP_ALL, ref sa);
                if (keepDesk == IntPtr.Zero) throw new Win32Exception(Marshal.GetLastWin32Error(), "CreateDesktop");
            }

            if (newWinsta) {
                IntPtr sd; uint sz;
                if (!ConvertStringSecurityDescriptorToSecurityDescriptor("D:(A;;GA;;;WD)", 1, out sd, out sz)) throw new Win32Exception();
                var sa = new SECURITY_ATTRIBUTES { nLength = Marshal.SizeOf(typeof(SECURITY_ATTRIBUTES)), lpSecurityDescriptor = sd };
                string tag = "crowntvm-" + System.Diagnostics.Process.GetCurrentProcess().Id;
                IntPtr oldWs = GetProcessWindowStation();
                IntPtr nws = CreateWindowStation(null, 0, WINSTA_ALL, ref sa);
                if (nws == IntPtr.Zero) throw new Win32Exception(Marshal.GetLastWin32Error(), "CreateWindowStation");
                tag = ObjName(nws);
                if (!SetProcessWindowStation(nws)) throw new Win32Exception(Marshal.GetLastWin32Error(), "SetProcessWindowStation");
                keepDesk = CreateDesktop("Default", IntPtr.Zero, IntPtr.Zero, 0, DESKTOP_ALL, ref sa);
                int le = Marshal.GetLastWin32Error();
                SetProcessWindowStation(oldWs);
                if (keepDesk == IntPtr.Zero) throw new Win32Exception(le, "CreateDesktop in new winsta");
                GC.KeepAlive(nws);
                wsName = tag; deskName = "Default";
            }

            var si = new STARTUPINFO(); si.cb = Marshal.SizeOf(si);
            si.lpDesktop = wsName + "\\" + deskName;
            PROCESS_INFORMATION pi;
            if (!CreateProcessAsUser(rtok, null, new StringBuilder(cmd), IntPtr.Zero, IntPtr.Zero, false, CREATE_NO_WINDOW, IntPtr.Zero, null, ref si, out pi))
                throw new Win32Exception();
            WaitForSingleObject(pi.hProcess, INFINITE);
            uint code; GetExitCodeProcess(pi.hProcess, out code);
            GC.KeepAlive(keepDesk);
            return (int)code;
        } catch (Exception e) {
            var we = e as Win32Exception; Console.Error.WriteLine("drop-admin: " + e.Message + (we != null ? " (win32 " + we.NativeErrorCode + ")" : ""));
            return 3;
        }
    }
}
