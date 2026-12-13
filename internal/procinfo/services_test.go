package procinfo

import "testing"

func TestServiceApp(t *testing.T) {
	for _, c := range []struct {
		keys, names []string
		key, name   string
	}{
		{[]string{"dosvc"}, []string{"Delivery Optimization"}, "win:update", "Windows Update"},
		{[]string{"bits", "wuauserv"}, []string{"Background Intelligent Transfer Service", "Windows Update"}, "win:update", "Windows Update"},
		{[]string{"dosvc", "wpnservice"}, []string{"Delivery Optimization", "Windows Push Notifications"}, "svc:dosvc+wpnservice", "Delivery Optimization, Windows Push Notifications"},
		{[]string{"foo"}, []string{"Foo Service"}, "svc:foo", "Foo Service"},
	} {
		a := serviceApp(c.keys, c.names, `C:\Windows\System32\svchost.exe`)
		if a.Key != c.key || a.Name != c.name || a.Kind != KindService {
			t.Errorf("%v: got %+v", c.keys, a)
		}
	}
}
