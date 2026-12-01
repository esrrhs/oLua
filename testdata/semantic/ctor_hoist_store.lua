local function f()
    local box={}
    local sum=0
    for i=1,3 do
        local record={x=2,y=3}
        box[i]=record
        sum=sum+record.x+record.y
    end
    return sum,box[1]~=box[2]
end
return f()
