package cn.rectcircle.fncpn;

import android.content.Context;
import android.net.*;
import android.os.Build;
import android.os.ParcelFileDescriptor;
import android.telephony.SubscriptionManager;
import org.json.JSONArray;
import org.json.JSONObject;
import java.net.InetAddress;
import java.net.NetworkInterface;
import java.net.UnknownHostException;

/** Physical-network adapter. Does not request VPN authorization or create a TUN. */
final class PhysicalNetwork {
 private static PhysicalNetwork instance;
 static synchronized PhysicalNetwork get(Context context) {
  if(instance==null)instance=new PhysicalNetwork(context.getApplicationContext());
  return instance;
 }
 private final Context context;
 private final ConnectivityManager connectivity;
 private final android.os.Handler refreshHandler = new android.os.Handler(android.os.Looper.getMainLooper());
 private final Runnable refresh = this::changed;
 private void scheduleRefresh() {
    refreshHandler.removeCallbacks(refresh);
    refreshHandler.post(refresh);
 }
 private static final class ReadyNetwork {
    final Network network;
    final NetworkCapabilities capabilities;
    final LinkProperties properties;

    ReadyNetwork(Network network, NetworkCapabilities capabilities, LinkProperties properties) {
        this.network = network;
        this.capabilities = capabilities;
        this.properties = properties;
    }
 }
 private volatile ReadyNetwork physical;
 private final ConnectivityManager.NetworkCallback callback=new ConnectivityManager.NetworkCallback(){
  @Override public void onAvailable(Network n){scheduleRefresh();}
  @Override public void onLost(Network n){scheduleRefresh();}
  @Override public void onCapabilitiesChanged(Network n,NetworkCapabilities c){scheduleRefresh();}
  @Override public void onLinkPropertiesChanged(Network n,LinkProperties p){scheduleRefresh();}
 };
 private final ConnectivityManager.NetworkCallback defaultCallback = new ConnectivityManager.NetworkCallback() {
    @Override public void onAvailable(Network n) { scheduleRefresh(); }
    @Override public void onLost(Network n) { scheduleRefresh(); }
 };
 private PhysicalNetwork(Context context){
  this.context=context;connectivity=(ConnectivityManager)context.getSystemService(Context.CONNECTIVITY_SERVICE);
  connectivity.registerNetworkCallback(new NetworkRequest.Builder().addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET).addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN).build(),callback);
  connectivity.registerDefaultNetworkCallback(defaultCallback);
  chooseNetwork();
 }
    private synchronized void chooseNetwork() {
        ReadyNetwork selected = null;
        Network active = connectivity.getActiveNetwork();
        for (Network network : connectivity.getAllNetworks()) {
            NetworkCapabilities capabilities = connectivity.getNetworkCapabilities(network);
            if (capabilities == null || !capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
                    || !capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)) continue;
            LinkProperties properties = connectivity.getLinkProperties(network);
            if (properties == null || properties.getLinkAddresses().isEmpty()) continue;
            ReadyNetwork candidate = new ReadyNetwork(network, capabilities, properties);
            if (network.equals(active)) {
                selected = candidate;
                break;
            }
            if (selected == null || prefer(candidate, selected)) selected = candidate;
        }
        physical = selected;
        FnVpnService service = Bridge.service;
        if (service != null && service.isReady()) {
            service.setUnderlyingNetworks(selected == null ? new Network[]{} : new Network[]{selected.network});
        }
    }
    private static boolean prefer(ReadyNetwork candidate, ReadyNetwork selected) {
        boolean validated = candidate.capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED);
        boolean previousValidated = selected.capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED);
        if (validated != previousValidated) return validated;
        return candidate.capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                && !selected.capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI);
    }
    private InetAddress[] resolve(String host) throws Exception {
        Network initial = network();
        try {
            return initial.getAllByName(host);
        } catch (UnknownHostException failure) {
            chooseNetwork();
            ReadyNetwork selected = physical;
            if (selected == null || initial.equals(selected.network)) throw failure;
            SupportLog.event(context, "physical_network_changed_during_dns", null);
            scheduleRefresh();
            return selected.network.getAllByName(host);
        }
    }
    private void changed() { chooseNetwork(); SupportLog.event(context,"physical_network_changed",null); Bridge.networkChanged(); }
    private ReadyNetwork readyNetwork() throws Exception {
        ReadyNetwork result = physical;
        if (result == null) throw new Exception("等待物理网络就绪");
        return result;
    }
    Network network() throws Exception {
        return readyNetwork().network;
    }
    private static int dataSubscriptionId() {
        try {
            if (Build.VERSION.SDK_INT >= 30) {
                int active = SubscriptionManager.getActiveDataSubscriptionId();
                if (active >= 0) return active;
            }
            return SubscriptionManager.getDefaultDataSubscriptionId();
        } catch (RuntimeException unavailable) {
            return SubscriptionManager.INVALID_SUBSCRIPTION_ID;
        }
    }
    Object dispatch(String method,JSONObject input) throws Exception {
      switch(method){
        case "network.snapshot": {
            ReadyNetwork selected = readyNetwork();
            Network n = selected.network;
            LinkProperties p = selected.properties;
            String name = p.getInterfaceName();
            NetworkInterface iface=name==null?null:NetworkInterface.getByName(name);
            JSONArray prefixes=new JSONArray(),addresses=new JSONArray(),gateways=new JSONArray(),transports=new JSONArray();
            NetworkCapabilities capabilities = selected.capabilities;
            {
                if(capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI))transports.put("wifi");
                if(capabilities.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR))transports.put("cellular");
                if(capabilities.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET))transports.put("ethernet");
                if(capabilities.hasTransport(NetworkCapabilities.TRANSPORT_BLUETOOTH))transports.put("bluetooth");
                if(transports.length()==0)transports.put("other");
            }
            for(android.net.RouteInfo route:p.getRoutes())if(route.isDefaultRoute()&&route.getGateway()!=null)gateways.put(route.getGateway().getHostAddress().split("%")[0]);
            for(LinkAddress address:p.getLinkAddresses()) {
                String ip=address.getAddress().getHostAddress().split("%")[0];
                addresses.put(ip);prefixes.put(ip+"/"+address.getPrefixLength());
            }
            // Some Android builds hide NetworkInterface metadata. Go's Android
            // socket adapter uses Network.bindSocket, not this display index.
            return new JSONObject().put("name",name==null?"android-physical":name).put("index",iface==null?1:iface.getIndex())
                .put("metered",!capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED)).put("identity",n.toString() + ":" + p.getRoutes().stream().filter(route -> route.isDefaultRoute()).map(route -> String.valueOf(route.getGateway())).sorted().collect(java.util.stream.Collectors.joining(",")) + ":" + p.getDnsServers().toString()).put("prefixes",prefixes).put("addresses",addresses).put("dataSubscriptionId", capabilities.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) ? dataSubscriptionId() : SubscriptionManager.INVALID_SUBSCRIPTION_ID).put("transports",transports).put("gateways",gateways);
        }
        case "network.resolve": {
            JSONArray result=new JSONArray();for(InetAddress ip:resolve(input.getString("host")))result.put(ip.getHostAddress().split("%")[0]);return result;
        }
        case "network.dns": {
            LinkProperties p=readyNetwork().properties;JSONArray servers=new JSONArray();for(InetAddress ip:p.getDnsServers())servers.put(ip.getHostAddress());
            String tlsName=Build.VERSION.SDK_INT>=28?p.getPrivateDnsServerName():null;
            return new JSONObject().put("servers",servers).put("tlsName",tlsName==null?"":tlsName);
        }
        case "network.protect": {
            int fd=input.getInt("fd");if(fd<0)throw new Exception("Invalid socket descriptor");
            FnVpnService service=Bridge.service;
            if(service!=null&&!service.protect(fd))throw new Exception("Cannot protect VPN transport socket");
            try(ParcelFileDescriptor duplicate=ParcelFileDescriptor.fromFd(fd)){network().bindSocket(duplicate.getFileDescriptor());}
            return JSONObject.NULL;
        }
default:throw new Exception("Unsupported physical network operation");
      }
    }
}
